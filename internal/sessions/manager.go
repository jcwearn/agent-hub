// Package sessions runs session pods: one per active thread, each with the
// thread's workspace PVC. It starts them on demand, stops them when idle or
// to make room, notices when one dies, and deletes workspaces nobody has
// used for a long time. Every change is in the audit log.
package sessions

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/jcwearn/agent-hub/internal/store"
)

// ErrBusy is returned when every session slot is taken by a session that is
// working, so none can be stopped to make room.
var ErrBusy = errors.New("all sessions are busy")

// EventSession is the transcript event recording a session starting, stopping
// or crashing.
const EventSession = "session"

// actorController is who the audit log names for what the manager does on its
// own.
const actorController = "controller"

// Config is how session pods are built and managed.
type Config struct {
	Namespace      string
	Image          string
	ServiceAccount string
	StorageClass   string
	WorkspaceSize  resource.Quantity
	// ControllerURL is the controller's session port as session pods reach
	// it, e.g. http://agent-hub.agent-hub.svc:8081.
	ControllerURL string
	GitBotName    string
	GitBotEmail   string
	// Cap is the most sessions alive at once.
	Cap int
	// Idle is how long an idle session lives before it is stopped.
	Idle time.Duration
	// StartTimeout is how long a new pod has to connect.
	StartTimeout time.Duration
	// SilenceTimeout is how long a connected session may go unheard before
	// it is treated as crashed.
	SilenceTimeout time.Duration
	// StallTimeout is how long a running session may store nothing (no SDK
	// message, no permission card) before it is stopped: it is waiting on a
	// card nobody answered, or its host is stuck.
	StallTimeout time.Duration
	// Retention is how long a workspace outlives its thread's last activity.
	Retention time.Duration
	// PurgeAfter is how long a deleted thread can be restored before it is
	// deleted for good, with its workspace.
	PurgeAfter time.Duration
	// Interval is how often pods are reconciled with the sessions table.
	Interval time.Duration
	// GitHubOwner, when set, is the account whose repos session pods reach
	// through the controller's github-proxy. Unset, the proxy is off and pods
	// get no GitHub wiring.
	GitHubOwner string
	// KubeView mounts the session ServiceAccount's token, for the read-only
	// cluster view its RBAC grants. Off, session pods have no API access.
	KubeView bool
}

func (c Config) relayURL() string {
	u, _ := url.Parse(c.ControllerURL)
	u.Scheme = map[string]string{"https": "wss"}[u.Scheme]
	if u.Scheme == "" {
		u.Scheme = "ws"
	}
	return u.JoinPath("session", "ws").String()
}

func (c Config) githubURL() string {
	u, _ := url.Parse(c.ControllerURL)
	return u.JoinPath("github").String()
}

func (c Config) proxyURL() string {
	u, _ := url.Parse(c.ControllerURL)
	return u.JoinPath("anthropic").String()
}

// Validate reports the first problem with the configuration.
func (c Config) Validate() error {
	u, err := url.Parse(c.ControllerURL)
	switch {
	case c.Namespace == "" || c.Image == "" || c.ServiceAccount == "" || c.StorageClass == "":
		return errors.New("namespace, image, service account and storage class are required")
	case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "":
		return fmt.Errorf("controller URL %q must be an absolute http(s) URL", c.ControllerURL)
	case c.GitBotName == "" || c.GitBotEmail == "":
		return errors.New("the git bot name and email are required")
	case c.Cap < 1:
		return errors.New("the session cap must be at least 1")
	case c.Idle <= 0 || c.StartTimeout <= 0 || c.SilenceTimeout <= 0 || c.StallTimeout <= 0 || c.Retention <= 0 || c.Interval <= 0 || c.PurgeAfter <= 0:
		return errors.New("every duration must be positive")
	}
	return nil
}

// Store is what the manager needs from the database.
type Store interface {
	Thread(ctx context.Context, id int64) (store.Thread, error)
	ThreadAny(ctx context.Context, id int64) (store.Thread, *time.Time, error)
	PurgeableThreads(ctx context.Context, olderThan time.Duration, limit int) ([]int64, error)
	PurgeThread(ctx context.Context, id int64, olderThan time.Duration) (store.Thread, error)
	CreateSession(ctx context.Context, threadID int64, pod string, tokenHash []byte) (store.Session, error)
	LiveSession(ctx context.Context, threadID int64) (store.Session, error)
	LiveSessions(ctx context.Context) ([]store.Session, error)
	StalledSessions(ctx context.Context, olderThan time.Duration) ([]store.StalledSession, error)
	EndSession(ctx context.Context, id int64, state, reason string) (store.Session, error)
	RunningTurn(ctx context.Context, threadID int64) (store.Turn, error)
	EndTurn(ctx context.Context, id int64, status string, usage json.RawMessage, reason string) (store.Turn, store.Event, error)
	AppendEvent(ctx context.Context, threadID int64, turnID *int64, kind string, payload json.RawMessage) (store.Event, error)
	Audit(ctx context.Context, e store.AuditEvent) (store.AuditEvent, error)
}

// Manager owns the session pods. There is one controller replica, so one
// Manager, and its mutex serialises every change to pods and sessions.
type Manager struct {
	cfg     Config
	store   Store
	kube    kubernetes.Interface
	metrics *metrics
	now     func() time.Time
	started time.Time
	// OnEvent, if set, is called with every transcript event the manager
	// appends, for live subscribers.
	OnEvent func(store.Event)

	mu     sync.Mutex
	lastGC time.Time

	// purgeMu guards lastPurge. Purging runs outside mu, so starting and
	// stopping sessions never wait on it.
	purgeMu   sync.Mutex
	lastPurge time.Time

	seenMu sync.Mutex
	seen   map[int64]time.Time
}

// New returns a Manager. Its metrics register with reg.
func New(cfg Config, st Store, kube kubernetes.Interface, reg prometheus.Registerer) *Manager {
	m := &Manager{cfg: cfg, store: st, kube: kube, metrics: newMetrics(reg), now: time.Now, seen: map[int64]time.Time{}}
	m.started = m.now()
	return m
}

// Heartbeat records that a session was heard from just now.
func (m *Manager) Heartbeat(sessionID int64) {
	m.seenMu.Lock()
	m.seen[sessionID] = m.now()
	m.seenMu.Unlock()
}

// lastSeen is when a session was last heard from. A controller that has just
// started has heard nothing yet, so its start counts.
func (m *Manager) lastSeen(sessionID int64) time.Time {
	m.seenMu.Lock()
	defer m.seenMu.Unlock()
	if t, ok := m.seen[sessionID]; ok && t.After(m.started) {
		return t
	}
	return m.started
}

func (m *Manager) forget(sessionID int64) {
	m.seenMu.Lock()
	delete(m.seen, sessionID)
	m.seenMu.Unlock()
}

// Ensure returns the thread's live session, starting one if it has none. At
// the cap it first stops the longest-idle session, or fails with ErrBusy if
// every session is working. It does not wait for the pod: messages queue
// until agent-host connects.
func (m *Manager) Ensure(ctx context.Context, threadID int64, actor string) (store.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if s, err := m.store.LiveSession(ctx, threadID); err == nil {
		return s, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return store.Session{}, err
	}
	th, err := m.store.Thread(ctx, threadID)
	if err != nil {
		return store.Session{}, err
	}

	live, err := m.store.LiveSessions(ctx)
	if err != nil {
		return store.Session{}, err
	}
	if len(live) >= m.cfg.Cap {
		victim, ok := longestIdle(live)
		if !ok {
			return store.Session{}, ErrBusy
		}
		m.end(ctx, victim, store.SessionStopped, outcomeEvicted, actorController,
			fmt.Sprintf("stopped to make room for thread %d", threadID))
	}

	if err := m.ensurePVC(ctx, threadID, actor); err != nil {
		return store.Session{}, fmt.Errorf("workspace: %w", err)
	}
	token, hash, err := newToken()
	if err != nil {
		return store.Session{}, err
	}
	name, err := podName(threadID)
	if err != nil {
		return store.Session{}, err
	}
	sess, err := m.store.CreateSession(ctx, threadID, name, hash)
	if err != nil {
		return store.Session{}, err
	}
	if err := m.createPod(ctx, sess, token, th.Model, th.Mode); err != nil {
		m.end(ctx, sess, store.SessionCrashed, outcomeFailedStart, actorController, "could not create the pod: "+err.Error())
		return store.Session{}, fmt.Errorf("start session: %w", err)
	}

	m.Heartbeat(sess.ID)
	m.metrics.started.Inc()
	m.audit(ctx, actor, threadID, "session.start", "pod/"+name, "", map[string]any{"session": sess.ID, "model": th.Model, "mode": th.Mode})
	m.event(ctx, sess, store.SessionStarting, "")
	slog.Info("session started", "thread", threadID, "session", sess.ID, "pod", name)
	return sess, nil
}

// Stop ends the thread's live session, if it has one. actor is who asked.
func (m *Manager) Stop(ctx context.Context, threadID int64, actor string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.store.LiveSession(ctx, threadID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	m.end(ctx, s, store.SessionStopped, outcomeManual, actor, "stopped by "+actor)
	return nil
}

// longestIdle picks the eviction victim: the least recently active idle
// session. live is ordered least recently active first.
func longestIdle(live []store.Session) (store.Session, bool) {
	for _, s := range live {
		if s.State == store.SessionIdle {
			return s, true
		}
	}
	return store.Session{}, false
}

func podName(threadID int64) (string, error) {
	b := make([]byte, 3)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return fmt.Sprintf("session-%d-%s", threadID, hex.EncodeToString(b)), nil
}

func (m *Manager) ensurePVC(ctx context.Context, threadID int64, actor string) error {
	pvcs := m.kube.CoreV1().PersistentVolumeClaims(m.cfg.Namespace)
	_, err := pvcs.Get(ctx, PVCName(threadID), metav1.GetOptions{})
	if err == nil || !apierrors.IsNotFound(err) {
		return err
	}
	if _, err := pvcs.Create(ctx, buildPVC(m.cfg, threadID), metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
		return err
	}
	m.audit(ctx, actor, threadID, "workspace.create", "pvc/"+PVCName(threadID), "", nil)
	return nil
}

func (m *Manager) createPod(ctx context.Context, s store.Session, token, model, mode string) error {
	if _, err := m.kube.CoreV1().Secrets(m.cfg.Namespace).Create(ctx,
		buildSecret(m.cfg, s.ThreadID, s.ID, s.Pod, token), metav1.CreateOptions{}); err != nil {
		return err
	}
	_, err := m.kube.CoreV1().Pods(m.cfg.Namespace).Create(ctx, buildPod(m.cfg, s.ThreadID, s.ID, s.Pod, model, mode), metav1.CreateOptions{})
	return err
}

// end finishes a session: it revokes the token first, so a pod that is slow to
// die can do nothing more, then closes its open turn and deletes the pod and
// Secret. Failures past the revocation are logged; reconcile deletes anything
// left behind.
func (m *Manager) end(ctx context.Context, s store.Session, state, outcome, actor, reason string) {
	if _, err := m.store.EndSession(ctx, s.ID, state, reason); err != nil && !errors.Is(err, store.ErrSessionEnded) {
		slog.Error("end session", "session", s.ID, "err", err)
		return
	}
	if t, err := m.store.RunningTurn(ctx, s.ThreadID); err == nil && t.SessionID == s.ID {
		status := store.TurnInterrupted
		if state == store.SessionCrashed {
			status = store.TurnFailed
		}
		if _, e, err := m.store.EndTurn(ctx, t.ID, status, nil, reason); err != nil {
			slog.Error("end turn", "turn", t.ID, "err", err)
		} else {
			m.publish(e)
		}
	}
	m.deletePod(ctx, s.Pod)
	m.forget(s.ID)
	m.metrics.ended.WithLabelValues(outcome).Inc()

	kind := "session.stop"
	if state == store.SessionCrashed {
		kind = "session.crash"
	}
	m.audit(ctx, actor, s.ThreadID, kind, "pod/"+s.Pod, outcome, map[string]any{"session": s.ID, "reason": reason})
	m.event(ctx, s, state, reason)
	slog.Info("session ended", "thread", s.ThreadID, "session", s.ID, "state", state, "reason", reason)
}

func (m *Manager) deletePod(ctx context.Context, name string) {
	grace := int64(10)
	if err := m.kube.CoreV1().Pods(m.cfg.Namespace).Delete(ctx, name,
		metav1.DeleteOptions{GracePeriodSeconds: &grace}); err != nil && !apierrors.IsNotFound(err) {
		slog.Error("delete pod", "pod", name, "err", err)
	}
	if err := m.kube.CoreV1().Secrets(m.cfg.Namespace).Delete(ctx, name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		slog.Error("delete secret", "secret", name, "err", err)
	}
}

// Run reconciles every Interval until ctx ends, starting now.
func (m *Manager) Run(ctx context.Context) {
	t := time.NewTicker(m.cfg.Interval)
	defer t.Stop()
	for {
		if err := m.Reconcile(ctx); err != nil && ctx.Err() == nil {
			slog.Error("reconcile sessions", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Reconcile compares the sessions table with the pods that exist. A live
// session whose pod is gone, has exited, never connected or has gone silent
// is crashed; an idle one past its time is stopped, and so is a running one
// that has stored nothing for StallTimeout; a pod or Secret with no
// live session is deleted. Once an hour it also purges threads deleted
// more than PurgeAfter ago and deletes stale workspaces.
func (m *Manager) Reconcile(ctx context.Context) error {
	m.purgeThreads(ctx)

	m.mu.Lock()
	defer m.mu.Unlock()

	selector := metav1.ListOptions{LabelSelector: LabelApp + "=" + AppValue}
	pods, err := m.kube.CoreV1().Pods(m.cfg.Namespace).List(ctx, selector)
	if err != nil {
		return fmt.Errorf("list pods: %w", err)
	}
	live, err := m.store.LiveSessions(ctx)
	if err != nil {
		return err
	}
	stalled := map[int64]store.StalledSession{}
	if list, err := m.store.StalledSessions(ctx, m.cfg.StallTimeout); err != nil {
		slog.Error("list stalled sessions", "err", err)
	} else {
		for _, s := range list {
			stalled[s.ID] = s
		}
	}
	byName := map[string]*corev1.Pod{}
	for i := range pods.Items {
		byName[pods.Items[i].Name] = &pods.Items[i]
	}

	now := m.now()
	keep := map[string]bool{}
	active := 0
	for _, s := range live {
		p := byName[s.Pod]
		switch {
		case p == nil:
			m.end(ctx, s, store.SessionCrashed, outcomeCrashed, actorController, "the pod disappeared")
		case p.Status.Phase == corev1.PodFailed || p.Status.Phase == corev1.PodSucceeded:
			m.end(ctx, s, store.SessionCrashed, outcomeCrashed, actorController, podExit(p))
		case s.State == store.SessionStarting && now.Sub(s.StartedAt) > m.cfg.StartTimeout:
			m.end(ctx, s, store.SessionCrashed, outcomeCrashed, actorController,
				fmt.Sprintf("agent-host did not connect within %s%s", m.cfg.StartTimeout, podWaiting(p)))
		case s.State != store.SessionStarting && now.Sub(m.lastSeen(s.ID)) > m.cfg.SilenceTimeout:
			m.end(ctx, s, store.SessionCrashed, outcomeCrashed, actorController,
				fmt.Sprintf("agent-host went silent for more than %s", m.cfg.SilenceTimeout))
		case s.State == store.SessionIdle && now.Sub(s.LastActive) > m.cfg.Idle:
			m.end(ctx, s, store.SessionStopped, outcomeIdle, actorController,
				fmt.Sprintf("idle for more than %s", m.cfg.Idle))
		case s.State == store.SessionRunning && stalled[s.ID].ID == s.ID:
			reason := fmt.Sprintf("no activity for more than %s", m.cfg.StallTimeout)
			if stalled[s.ID].CardOpen {
				reason = fmt.Sprintf("waited more than %s on an unanswered card", m.cfg.StallTimeout)
			}
			m.end(ctx, s, store.SessionStopped, outcomeStalled, actorController, reason)
		default:
			keep[s.Pod] = true
			active++
		}
	}
	m.metrics.active.Set(float64(active))

	for name := range byName {
		if !keep[name] && byName[name].DeletionTimestamp == nil {
			slog.Info("deleting a pod with no live session", "pod", name)
			m.deletePod(ctx, name)
		}
	}
	secrets, err := m.kube.CoreV1().Secrets(m.cfg.Namespace).List(ctx, selector)
	if err != nil {
		return fmt.Errorf("list secrets: %w", err)
	}
	for _, sec := range secrets.Items {
		if !keep[sec.Name] {
			if err := m.kube.CoreV1().Secrets(m.cfg.Namespace).Delete(ctx, sec.Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
				slog.Error("delete secret", "secret", sec.Name, "err", err)
			}
		}
	}

	if now.Sub(m.lastGC) >= time.Hour {
		if err := m.collectWorkspaces(ctx, keep, live); err != nil {
			return fmt.Errorf("workspace GC: %w", err)
		}
		m.lastGC = now
	}
	return nil
}

// purgeBatch caps how many threads one pass purges.
const purgeBatch = 20

// purgeThreads deletes for good, once an hour, the threads deleted more
// than PurgeAfter ago. Their workspaces go in the next workspace pass.
func (m *Manager) purgeThreads(ctx context.Context) {
	m.purgeMu.Lock()
	defer m.purgeMu.Unlock()
	if m.now().Sub(m.lastPurge) < time.Hour {
		return
	}
	ids, err := m.store.PurgeableThreads(ctx, m.cfg.PurgeAfter, purgeBatch)
	if err != nil {
		slog.Error("list threads to purge", "err", err)
		return
	}
	for _, id := range ids {
		th, err := m.store.PurgeThread(ctx, id, m.cfg.PurgeAfter)
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				slog.Error("purge thread", "thread", id, "err", err)
			}
			continue
		}
		m.audit(ctx, actorController, id, "thread.purge", fmt.Sprintf("thread:%d", id), "",
			map[string]any{"title": th.Title, "reason": fmt.Sprintf("deleted more than %s ago", m.cfg.PurgeAfter)})
		slog.Info("thread purged", "thread", id)
	}
	m.lastPurge = m.now()
}

// collectWorkspaces deletes the PVCs of threads with no live session and no
// activity for Retention, and of threads that no longer exist. A deleted
// thread keeps its workspace, for a restore, until it is purged.
func (m *Manager) collectWorkspaces(ctx context.Context, keep map[string]bool, live []store.Session) error {
	busy := map[int64]bool{}
	for _, s := range live {
		if keep[s.Pod] {
			busy[s.ThreadID] = true
		}
	}
	pvcs, err := m.kube.CoreV1().PersistentVolumeClaims(m.cfg.Namespace).List(ctx,
		metav1.ListOptions{LabelSelector: LabelApp + "=" + AppValue})
	if err != nil {
		return err
	}
	for _, pvc := range pvcs.Items {
		threadID, err := strconv.ParseInt(pvc.Labels[LabelThread], 10, 64)
		if err != nil || busy[threadID] || pvc.DeletionTimestamp != nil {
			continue
		}
		var reason string
		th, deleted, err := m.store.ThreadAny(ctx, threadID)
		switch {
		case errors.Is(err, store.ErrNotFound):
			reason = "the thread no longer exists"
		case err != nil:
			return err
		case deleted != nil:
			continue
		case m.now().Sub(th.UpdatedAt) > m.cfg.Retention:
			reason = fmt.Sprintf("no activity for more than %s", m.cfg.Retention)
		default:
			continue
		}
		if err := m.kube.CoreV1().PersistentVolumeClaims(m.cfg.Namespace).Delete(ctx, pvc.Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			slog.Error("delete workspace", "pvc", pvc.Name, "err", err)
			continue
		}
		m.metrics.workspacesDeleted.Inc()
		m.audit(ctx, actorController, threadID, "workspace.delete", "pvc/"+pvc.Name, "", map[string]any{"reason": reason})
		slog.Info("workspace deleted", "pvc", pvc.Name, "reason", reason)
	}
	return nil
}

// podExit describes why a pod's container stopped.
func podExit(p *corev1.Pod) string {
	for _, cs := range p.Status.ContainerStatuses {
		if t := cs.State.Terminated; t != nil {
			msg := fmt.Sprintf("agent-host exited with code %d (%s)", t.ExitCode, t.Reason)
			if t.Message != "" {
				msg += ": " + t.Message
			}
			return msg
		}
	}
	if p.Status.Reason != "" {
		return fmt.Sprintf("the pod %s: %s", p.Status.Reason, p.Status.Message)
	}
	return "the pod ended (" + string(p.Status.Phase) + ")"
}

// podWaiting says why a pod's container has not started, if it says.
func podWaiting(p *corev1.Pod) string {
	for _, cs := range p.Status.ContainerStatuses {
		if w := cs.State.Waiting; w != nil && w.Reason != "" {
			return " (" + w.Reason + ")"
		}
	}
	return ""
}

func (m *Manager) audit(ctx context.Context, actor string, threadID int64, kind, target, decision string, payload map[string]any) {
	e := store.AuditEvent{Actor: actor, ThreadID: &threadID, Kind: kind, Target: target, Decision: decision}
	if payload != nil {
		e.Payload, _ = json.Marshal(payload)
	}
	if _, err := m.store.Audit(ctx, e); err != nil {
		slog.Error("audit", "kind", kind, "err", err)
	}
}

func (m *Manager) event(ctx context.Context, s store.Session, state, reason string) {
	payload, _ := json.Marshal(map[string]any{"session": s.ID, "state": state, "reason": reason})
	e, err := m.store.AppendEvent(ctx, s.ThreadID, nil, EventSession, payload)
	if err != nil {
		slog.Error("session event", "session", s.ID, "err", err)
		return
	}
	m.publish(e)
}

func (m *Manager) publish(e store.Event) {
	if m.OnEvent != nil {
		m.OnEvent(e)
	}
}
