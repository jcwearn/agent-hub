// Package relay is the controller's end of the session WebSocket. It records
// what agent-host sends (complete SDK messages, state, deliveries, permission
// requests) in the thread's transcript, works out where turns start and end,
// publishes it all to the broker, and passes the user's messages and controls
// down to the host.
package relay

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/jcwearn/agent-hub/internal/broker"
	"github.com/jcwearn/agent-hub/internal/sessions"
	"github.com/jcwearn/agent-hub/internal/store"
)

// Event kinds the relay writes.
const (
	// EventSDK is a complete SDK message, as the host sent it.
	EventSDK = "sdk"
	// EventDelta is a token delta: published live, never stored.
	EventDelta = "delta"
	// EventAgentState is the host's turn state and background tasks.
	EventAgentState = "agent_state"
	// EventPermissionRequest is a tool call waiting for the user's decision.
	EventPermissionRequest = "permission_request"
	// EventPermissionDecision is the user's answer to one.
	EventPermissionDecision = "permission_decision"
	// EventPolicyDenied is a tool call agent-host's policy refused.
	EventPolicyDenied = "policy_denied"
	// EventUserAction is a handoff card the agent raised.
	EventUserAction = "user_action"
	// EventWorkspace is the thread's repos as agent-host checked them out.
	EventWorkspace = "workspace"
	// EventAgentError is the SDK session failing; the pod exits after it.
	EventAgentError = "agent_error"
)

// ErrNotConnected is returned when sending to a thread whose agent-host is not
// connected.
var ErrNotConnected = errors.New("the agent is not connected")

const (
	// maxFrame is the largest frame read from agent-host. An SDK message
	// carrying a large tool result can be several megabytes.
	maxFrame = 32 << 20
	// maxPayload is the largest SDK message stored whole. A larger one is
	// replaced by a marker naming its type and size.
	maxPayload = 1 << 20
	// helloTimeout is how long a new connection has to say hello.
	helloTimeout = 30 * time.Second
	// writeTimeout bounds every write to agent-host.
	writeTimeout = 10 * time.Second
	// GrantTTL is how long an approved GitHub action stays usable. The
	// command runs as soon as the card is approved, so this only needs to
	// cover the command reaching GitHub.
	GrantTTL = 10 * time.Minute
)

// Store is what the relay needs from the database.
type Store interface {
	SetSessionState(ctx context.Context, id int64, state string) (store.Session, error)
	SetThreadMode(ctx context.Context, id int64, mode string) (store.Thread, error)
	RaiseHandoff(ctx context.Context, h store.Handoff) error
	RequestApprovals(ctx context.Context, threadID int64, requestID string, reqs []store.ApprovalRequest) error
	DecideApprovals(ctx context.Context, threadID int64, requestID string, approve bool, by string, ttl time.Duration) ([]store.Approval, error)
	QueuedMessages(ctx context.Context, threadID int64) ([]store.Message, error)
	ThreadRepos(ctx context.Context, threadID int64) ([]string, error)
	MarkMessageDelivered(ctx context.Context, threadID, id int64) (*store.Event, error)
	RunningTurn(ctx context.Context, threadID int64) (store.Turn, error)
	StartTurn(ctx context.Context, sessionID int64, startedBy string) (store.Turn, store.Event, error)
	EndTurn(ctx context.Context, id int64, status string, usage json.RawMessage, reason string) (store.Turn, store.Event, error)
	AppendEvent(ctx context.Context, threadID int64, turnID *int64, kind string, payload json.RawMessage) (store.Event, error)
	AppendHostEvent(ctx context.Context, sessionID, seq int64, turnID *int64, kind string, payload json.RawMessage) (*store.Event, error)
	AckHostFrame(ctx context.Context, sessionID, seq int64) (bool, error)
	Audit(ctx context.Context, e store.AuditEvent) (store.AuditEvent, error)
}

// Relay holds the live connections, one per thread.
type Relay struct {
	store     Store
	broker    *broker.Broker
	heartbeat func(sessionID int64)
	// PingEvery is how often a connection is pinged. Every pong is a
	// heartbeat, so it must be well inside the manager's silence timeout.
	PingEvery time.Duration
	// FilesTimeout is how long a files request waits for agent-host.
	FilesTimeout time.Duration
	// OnTurnEnd, if set, is told how each turn the SDK reported ended:
	// status is a store.Turn* status, apiError the result's api_error_type.
	OnTurnEnd func(threadID int64, status, apiError string)

	mu    sync.Mutex
	conns map[int64]*conn
}

// New returns a Relay. heartbeat is called whenever a session is heard from.
func New(st Store, b *broker.Broker, heartbeat func(sessionID int64)) *Relay {
	return &Relay{store: st, broker: b, heartbeat: heartbeat, PingEvery: 30 * time.Second, FilesTimeout: 15 * time.Second, conns: map[int64]*conn{}}
}

// conn is one agent-host connection. Its reader goroutine owns acked, turn
// and pendingUser; interrupted is set from the API.
type conn struct {
	r      *Relay
	ws     *websocket.Conn
	sess   store.Session
	cancel context.CancelFunc

	acked int64
	turn  *store.Turn
	// pendingUser is set when a message is delivered during a running
	// turn: the next turn to start is the user's.
	pendingUser bool
	// mode is the permission mode last stored for the thread from this
	// connection's state frames.
	mode string

	// done is closed when the connection ends.
	done <-chan struct{}

	mu          sync.Mutex
	interrupted bool
	// calls are the files requests waiting for agent-host's answer, by id.
	calls map[string]chan up
}

// ServeHTTP accepts agent-host's WebSocket. It must sit behind
// sessions.Authenticate, which names the session.
func (r *Relay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	sess, ok := sessions.SessionFrom(req.Context())
	if !ok {
		http.Error(w, "no session", http.StatusUnauthorized)
		return
	}
	ws, err := websocket.Accept(w, req, nil)
	if err != nil {
		slog.Warn("relay: accept", "session", sess.ID, "err", err)
		return
	}
	defer func() { _ = ws.CloseNow() }()
	ws.SetReadLimit(maxFrame)

	ctx, cancel := context.WithCancel(req.Context())
	defer cancel()
	c := &conn{r: r, ws: ws, sess: sess, cancel: cancel, acked: sess.HostAcked, done: ctx.Done(), calls: map[string]chan up{}}
	if err := c.serve(ctx); err != nil && ctx.Err() == nil {
		slog.Warn("relay: connection closed", "thread", sess.ThreadID, "session", sess.ID, "err", err)
		_ = ws.Close(websocket.StatusInternalError, "")
		return
	}
	_ = ws.Close(websocket.StatusNormalClosure, "")
}

func (c *conn) serve(ctx context.Context) error {
	helloCtx, cancel := context.WithTimeout(ctx, helloTimeout)
	_, data, err := c.ws.Read(helloCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("waiting for hello: %w", err)
	}
	hello, err := parseUp(data)
	if err != nil {
		return fmt.Errorf("the first frame must be a hello: %w", err)
	}
	if hello.Type != "hello" {
		return fmt.Errorf("the first frame must be a hello, not %s", hello.Type)
	}
	resume := ""
	if hello.ResumeID != nil {
		resume = *hello.ResumeID
	}
	slog.Info("relay: agent-host connected", "thread", c.sess.ThreadID, "session", c.sess.ID,
		"sdk", hello.SDKVersion, "resume", resume, "acked", c.acked)
	c.r.heartbeat(c.sess.ID)

	if t, err := c.r.store.RunningTurn(ctx, c.sess.ThreadID); err == nil && t.SessionID == c.sess.ID {
		c.turn = &t
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if c.sess.State == store.SessionStarting {
		if _, err := c.r.store.SetSessionState(ctx, c.sess.ID, store.SessionIdle); err != nil {
			return err
		}
	}
	if err := c.write(ctx, welcomeFrame{Type: "welcome", Acked: c.acked}); err != nil {
		return err
	}

	c.r.register(c)
	defer c.r.unregister(c)

	// Registered first, so a message queued from now on is also sent by the
	// API; agent-host ignores a message id it has already queued. The
	// thread's repos go first, so a message that names one finds it checked
	// out.
	repos, err := c.r.store.ThreadRepos(ctx, c.sess.ThreadID)
	if err != nil {
		return err
	}
	if len(repos) > 0 {
		if err := c.write(ctx, checkoutFrame{Type: "checkout", Repos: repos}); err != nil {
			return err
		}
	}
	queued, err := c.r.store.QueuedMessages(ctx, c.sess.ThreadID)
	if err != nil {
		return err
	}
	for _, m := range queued {
		if err := c.write(ctx, newUserFrame(m)); err != nil {
			return err
		}
	}

	go c.ping(ctx)
	for {
		_, data, err := c.ws.Read(ctx)
		if err != nil {
			if websocket.CloseStatus(err) == websocket.StatusNormalClosure || ctx.Err() != nil {
				return nil
			}
			return err
		}
		c.r.heartbeat(c.sess.ID)
		f, err := parseUp(data)
		if err != nil {
			slog.Warn("relay: dropped a frame", "thread", c.sess.ThreadID, "err", err)
			continue
		}
		if err := c.handle(ctx, f); err != nil {
			return fmt.Errorf("%s frame %d: %w", f.Type, f.Seq, err)
		}
	}
}

// ping keeps the connection's heartbeat going while agent-host is quiet.
func (c *conn) ping(ctx context.Context) {
	t := time.NewTicker(c.r.PingEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		pctx, cancel := context.WithTimeout(ctx, c.r.PingEvery/2)
		err := c.ws.Ping(pctx)
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				slog.Warn("relay: ping failed", "thread", c.sess.ThreadID, "err", err)
				c.cancel()
			}
			return
		}
		c.r.heartbeat(c.sess.ID)
	}
}

// handle applies one frame. A sequenced frame already applied (resent after
// a reconnect) is acked again and otherwise skipped. An error closes the
// connection; agent-host reconnects and resends what was not acked.
func (c *conn) handle(ctx context.Context, f up) error {
	if f.Type == "delta" {
		c.r.broker.Publish(c.sess.ThreadID, broker.Message{Kind: EventDelta, Data: f.Message})
		return nil
	}
	if f.Type == "hello" {
		return errors.New("a second hello")
	}
	if f.Type == "files_result" {
		c.mu.Lock()
		ch := c.calls[f.ID]
		delete(c.calls, f.ID)
		c.mu.Unlock()
		if ch != nil {
			ch <- f
		}
		return nil
	}
	if f.Seq > c.acked {
		var err error
		switch f.Type {
		case "sdk":
			err = c.sdk(ctx, f)
		case "state":
			err = c.state(ctx, f)
		case "delivered":
			err = c.delivered(ctx, f)
		case "permission_request":
			err = c.permissionRequest(ctx, f)
		case "user_action":
			err = c.userAction(ctx, f)
		case "workspace":
			err = c.event(ctx, f.Seq, EventWorkspace, map[string]any{"repos": f.Repos, "skills": f.Skills})
		case "policy_denied":
			err = c.policyDenied(ctx, f)
		case "error":
			slog.Warn("relay: agent-host reported an error", "thread", c.sess.ThreadID, "err", f.errorText())
			err = c.event(ctx, f.Seq, EventAgentError, map[string]string{"message": f.errorText()})
		}
		if err != nil {
			return err
		}
		c.acked = f.Seq
	}
	return c.write(ctx, ackFrame{Type: "ack", Seq: f.Seq})
}

// policyDenied records a refusal in the audit log, then the transcript. A
// failure between the two closes the connection and the host resends the
// frame, so the audit row may be written twice but is never missing.
func (c *conn) policyDenied(ctx context.Context, f up) error {
	thread := c.sess.ThreadID
	payload, err := json.Marshal(map[string]any{
		"session": c.sess.ID, "tool": f.ToolName, "reason": f.Reason, "input": capPayload(f.Input),
	})
	if err != nil {
		return err
	}
	if _, err := c.r.store.Audit(ctx, store.AuditEvent{
		Actor:    fmt.Sprintf("session:%d", c.sess.ID),
		ThreadID: &thread,
		Kind:     "hook",
		Target:   f.Rule,
		Decision: "deny",
		Payload:  payload,
	}); err != nil {
		return err
	}
	slog.Info("relay: policy refused a tool call", "thread", thread, "tool", f.ToolName, "rule", f.Rule)
	return c.event(ctx, f.Seq, EventPolicyDenied, policyDenied{
		ToolName: f.ToolName, Input: capPayload(f.Input), Rule: f.Rule, Reason: f.Reason,
	})
}

type policyDenied struct {
	ToolName string          `json:"toolName"`
	Input    json.RawMessage `json:"input"`
	Rule     string          `json:"rule"`
	Reason   string          `json:"reason"`
}

type permissionRequest struct {
	ID          string          `json:"id"`
	ToolName    string          `json:"toolName"`
	Input       json.RawMessage `json:"input"`
	Title       string          `json:"title,omitempty"`
	Reason      string          `json:"reason,omitempty"`
	Suggestions json.RawMessage `json:"suggestions,omitempty"`
	Approvals   []approvalAsk   `json:"approvals,omitempty"`
}

// userAction records a handoff card the agent raised; the answer comes back
// through the chat API as a message.
func (c *conn) userAction(ctx context.Context, f up) error {
	h := store.Handoff{
		ThreadID: c.sess.ThreadID, RequestID: f.ID, Title: f.Title, Why: f.Why, Branch: f.Branch,
		Commands: f.Commands, Expected: f.Expected, Kind: store.HandoffAction, Repo: f.Repo,
	}
	if f.Kind == store.HandoffMerge {
		h.Kind = store.HandoffMerge
	}
	if err := c.r.store.RaiseHandoff(ctx, h); err != nil {
		return err
	}
	return c.event(ctx, f.Seq, EventUserAction, map[string]any{
		"id": f.ID, "title": f.Title, "why": f.Why, "branch": f.Branch, "commands": f.Commands, "expected": f.Expected,
		"kind": h.Kind, "repo": f.Repo,
	})
}

// permissionRequest records a card, and the GitHub actions it asks to
// approve as pending approvals: approving the card grants them. They come
// from agent-host, never from the browser that answers the card.
func (c *conn) permissionRequest(ctx context.Context, f up) error {
	var reqs []store.ApprovalRequest
	for _, a := range f.Approvals {
		if a.Repo != "" {
			reqs = append(reqs, store.ApprovalRequest{
				GrantKey: store.GrantKey{Action: a.Action, Repo: a.Repo, Target: a.Target}, Summary: a.Summary,
			})
		}
	}
	if len(reqs) > 0 {
		if err := c.r.store.RequestApprovals(ctx, c.sess.ThreadID, f.ID, reqs); err != nil {
			return err
		}
	}
	return c.event(ctx, f.Seq, EventPermissionRequest, permissionRequest{
		ID: f.ID, ToolName: f.ToolName, Input: capPayload(f.Input), Title: f.Title, Reason: f.Reason,
		Suggestions: f.Suggestions, Approvals: f.Approvals,
	})
}

// sdkHead is the part of an SDK message the relay reads.
type sdkHead struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	UUID    string `json:"uuid"`
	IsError bool   `json:"is_error"`
	// APIError is the API's error type when the turn ended on one, such as
	// rate_limit_error.
	APIError string          `json:"api_error_type"`
	Usage    json.RawMessage `json:"usage"`
	Errors   []string        `json:"errors"`
}

func (c *conn) sdk(ctx context.Context, f up) error {
	var head sdkHead
	_ = json.Unmarshal(f.Message, &head)
	// The model speaking with no turn running: the agent started one itself.
	if head.Type == "assistant" && c.turn == nil {
		if err := c.startTurn(ctx); err != nil {
			return err
		}
	}
	ev, err := c.r.store.AppendHostEvent(ctx, c.sess.ID, f.Seq, c.turnID(), EventSDK, capPayload(f.Message))
	if err != nil {
		// Postgres refuses some JSON (a \u0000 in a string, say). Store a
		// marker instead, or the host would resend this frame forever.
		slog.Warn("relay: storing an SDK message failed; storing a marker", "thread", c.sess.ThreadID, "type", head.Type, "err", err)
		marker, _ := json.Marshal(map[string]any{"type": head.Type, "subtype": head.Subtype, "uuid": head.UUID, "unstorable": true})
		if ev, err = c.r.store.AppendHostEvent(ctx, c.sess.ID, f.Seq, c.turnID(), EventSDK, marker); err != nil {
			return err
		}
	}
	if ev != nil {
		c.r.broker.PublishEvent(*ev)
	}
	if head.Type == "result" && c.turn != nil {
		status, reason := store.TurnCompleted, ""
		switch {
		case c.takeInterrupted():
			status = store.TurnInterrupted
		case head.Subtype != "success":
			status, reason = store.TurnFailed, strings.Join(append([]string{head.Subtype}, head.Errors...), ": ")
		case head.IsError:
			// The SDK says success when an API error ended the turn.
			status, reason = store.TurnFailed, cmp.Or(head.APIError, "error")
		}
		if err := c.endTurn(ctx, status, head.Usage, reason); err != nil {
			return err
		}
		if c.r.OnTurnEnd != nil {
			c.r.OnTurnEnd(c.sess.ThreadID, status, head.APIError)
		}
		return nil
	}
	return nil
}

func (c *conn) state(ctx context.Context, f up) error {
	state := store.SessionIdle
	if f.Turn != "idle" || len(f.Tasks) > 0 {
		state = store.SessionRunning
	}
	if _, err := c.r.store.SetSessionState(ctx, c.sess.ID, state); err != nil {
		return err
	}
	// The thread's next session starts in the mode this one is in, whether
	// the picker set it or the session left plan mode itself.
	if store.ValidMode(f.Mode) && f.Mode != c.mode {
		if _, err := c.r.store.SetThreadMode(ctx, c.sess.ThreadID, f.Mode); err != nil {
			return err
		}
		c.mode = f.Mode
	}
	switch {
	case f.Turn != "idle" && c.turn == nil:
		if err := c.startTurn(ctx); err != nil {
			return err
		}
	case f.Turn == "idle" && c.turn != nil:
		// The result normally ends the turn first; this covers a result
		// that never came.
		status := store.TurnCompleted
		if c.takeInterrupted() {
			status = store.TurnInterrupted
		}
		if err := c.endTurn(ctx, status, nil, ""); err != nil {
			return err
		}
	}
	payload := map[string]any{"turn": f.Turn, "tasks": f.Tasks}
	if f.Mode != "" {
		payload["mode"] = f.Mode
	}
	return c.event(ctx, f.Seq, EventAgentState, payload)
}

func (c *conn) delivered(ctx context.Context, f up) error {
	ev, err := c.r.store.MarkMessageDelivered(ctx, c.sess.ThreadID, f.MessageID)
	if errors.Is(err, store.ErrNotFound) {
		slog.Warn("relay: delivery of an unknown message", "thread", c.sess.ThreadID, "message", f.MessageID)
	} else if err != nil {
		return err
	}
	if ev != nil {
		c.r.broker.PublishEvent(*ev)
	}
	c.pendingUser = true
	if c.turn == nil {
		if err := c.startTurn(ctx); err != nil {
			return err
		}
	}
	_, err = c.r.store.AckHostFrame(ctx, c.sess.ID, f.Seq)
	return err
}

// event records payload as the event a sequenced frame carries.
func (c *conn) event(ctx context.Context, seq int64, kind string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	ev, err := c.r.store.AppendHostEvent(ctx, c.sess.ID, seq, c.turnID(), kind, raw)
	if err != nil {
		return err
	}
	if ev != nil {
		c.r.broker.PublishEvent(*ev)
	}
	return nil
}

// startTurn starts a turn: the user's if a message was delivered for it, the
// agent's otherwise.
func (c *conn) startTurn(ctx context.Context) error {
	by := store.StartedByAgent
	if c.pendingUser {
		by = store.StartedByUser
	}
	t, ev, err := c.r.store.StartTurn(ctx, c.sess.ID, by)
	if errors.Is(err, store.ErrTurnRunning) {
		t, err = c.r.store.RunningTurn(ctx, c.sess.ThreadID)
		if err != nil {
			return err
		}
		c.turn = &t
		return nil
	}
	if err != nil {
		return err
	}
	c.pendingUser = false
	c.turn = &t
	c.r.broker.PublishEvent(ev)
	return nil
}

func (c *conn) endTurn(ctx context.Context, status string, usage json.RawMessage, reason string) error {
	_, ev, err := c.r.store.EndTurn(ctx, c.turn.ID, status, usage, reason)
	c.turn = nil
	if errors.Is(err, store.ErrTurnEnded) {
		return nil
	}
	if err != nil {
		return err
	}
	c.r.broker.PublishEvent(ev)
	return nil
}

func (c *conn) turnID() *int64 {
	if c.turn == nil {
		return nil
	}
	id := c.turn.ID
	return &id
}

func (c *conn) takeInterrupted() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	was := c.interrupted
	c.interrupted = false
	return was
}

func (c *conn) write(ctx context.Context, frame any) error {
	raw, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	return c.ws.Write(ctx, websocket.MessageText, raw)
}

// capPayload stands a marker in for a message too large to store.
func capPayload(raw json.RawMessage) json.RawMessage {
	if len(raw) <= maxPayload {
		return raw
	}
	var head sdkHead
	_ = json.Unmarshal(raw, &head)
	marker, _ := json.Marshal(map[string]any{
		"type": head.Type, "subtype": head.Subtype, "uuid": head.UUID, "truncated": true, "bytes": len(raw),
	})
	return marker
}

func (r *Relay) register(c *conn) {
	r.mu.Lock()
	old := r.conns[c.sess.ThreadID]
	r.conns[c.sess.ThreadID] = c
	r.mu.Unlock()
	if old != nil {
		// A reconnect before the old connection was noticed dead.
		old.cancel()
	}
}

func (r *Relay) unregister(c *conn) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.conns[c.sess.ThreadID] == c {
		delete(r.conns, c.sess.ThreadID)
	}
}

func (r *Relay) conn(threadID int64) (*conn, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.conns[threadID]
	if c == nil {
		return nil, ErrNotConnected
	}
	return c, nil
}

func (r *Relay) send(ctx context.Context, threadID int64, frame any) error {
	c, err := r.conn(threadID)
	if err != nil {
		return err
	}
	return c.write(ctx, frame)
}

// SendUser passes a queued message to the thread's agent-host.
func (r *Relay) SendUser(ctx context.Context, threadID int64, m store.Message) error {
	return r.send(ctx, threadID, newUserFrame(m))
}

// Checkout has the thread's agent-host check out repos (owner/name). Send it
// before the message that names them.
func (r *Relay) Checkout(ctx context.Context, threadID int64, repos []string) error {
	return r.send(ctx, threadID, checkoutFrame{Type: "checkout", Repos: repos})
}

// Interrupt stops the thread's running turn.
func (r *Relay) Interrupt(ctx context.Context, threadID int64) error {
	c, err := r.conn(threadID)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.interrupted = true
	c.mu.Unlock()
	return c.write(ctx, interruptFrame{Type: "interrupt"})
}

// NewSession has the thread's agent-host drop its session: the next query
// starts a new one, cutting off any running turn.
func (r *Relay) NewSession(ctx context.Context, threadID int64) error {
	return r.send(ctx, threadID, newSessionFrame{Type: "new_session"})
}

// StopTask stops one of the thread's background tasks.
func (r *Relay) StopTask(ctx context.Context, threadID int64, taskID string) error {
	return r.send(ctx, threadID, stopTaskFrame{Type: "stop_task", TaskID: taskID})
}

// SetModel switches the thread's running session to model, or back to the
// default for "".
func (r *Relay) SetModel(ctx context.Context, threadID int64, model string) error {
	f := setModelFrame{Type: "set_model"}
	if model != "" {
		f.Model = &model
	}
	return r.send(ctx, threadID, f)
}

// SetMode switches the thread's running session to a permission mode.
func (r *Relay) SetMode(ctx context.Context, threadID int64, mode string) error {
	return r.send(ctx, threadID, setModeFrame{Type: "set_mode", Mode: mode})
}

// Decision is the user's answer to a permission request. Mode and Remember go
// only with Allow; the API checks that. Answers on a deny are the record of a
// partly answered AskUserQuestion: Message tells the model about them, and
// only the stored decision keeps them.
type Decision struct {
	Allow bool `json:"allow"`
	// Message is told to the model on a deny.
	Message string `json:"message,omitempty"`
	// Answers are AskUserQuestion's, keyed by question text.
	Answers map[string]string `json:"answers,omitempty"`
	// Mode is switched to before the tool runs (approving a plan).
	Mode string `json:"mode,omitempty"`
	// Remember applies the request's suggested allow rules for the session.
	Remember bool `json:"remember,omitempty"`
}

// Decide answers a permission request, and records the answer and who gave it.
// The GitHub actions the card asked about are granted (or refused) first: the
// command runs as soon as agent-host hears the answer.
func (r *Relay) Decide(ctx context.Context, threadID int64, id string, d Decision, by string) error {
	if _, err := r.conn(threadID); err != nil {
		return err
	}
	approvals, err := r.store.DecideApprovals(ctx, threadID, id, d.Allow, by, GrantTTL)
	if err != nil {
		return err
	}
	for _, a := range approvals {
		decision := "reject"
		if d.Allow {
			decision = "approve"
		}
		payload, _ := json.Marshal(map[string]any{"request": id, "approval": a.ID, "summary": a.Summary, "expiresAt": a.ExpiresAt})
		if _, err := r.store.Audit(ctx, store.AuditEvent{
			Actor: by, ThreadID: &threadID, Kind: "approval",
			Target: a.Action + " " + a.Repo + " " + a.Target, Decision: decision, Payload: payload,
		}); err != nil {
			return err
		}
	}
	f := permissionDecisionFrame{
		Type: "permission_decision", ID: id, Allow: d.Allow, Message: d.Message,
		Mode: d.Mode, Remember: d.Remember,
	}
	// agent-host takes answers only with allow, and would drop the frame.
	if d.Allow {
		f.Answers = d.Answers
	}
	if err := r.send(ctx, threadID, f); err != nil {
		return err
	}
	raw, err := json.Marshal(struct {
		ID string `json:"id"`
		Decision
		By string `json:"by"`
	}{id, d, by})
	if err != nil {
		return err
	}
	ev, err := r.store.AppendEvent(ctx, threadID, nil, EventPermissionDecision, raw)
	if err != nil {
		return err
	}
	r.broker.PublishEvent(ev)
	return nil
}
