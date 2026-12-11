package relay

import (
	"encoding/json"
	"fmt"
	"regexp"

	"github.com/jcwearn/agent-hub/internal/store"
)

// The frames the controller and agent-host exchange over the session
// WebSocket, mirroring agent-host/src/protocol.ts. Both sides' tests decode
// the fixtures in testdata/protocol/, so the two stay in step.

// up is any frame from agent-host. Which fields are set depends on Type.
// Message is the SDK message for sdk and delta frames, and a string for error
// frames.
type up struct {
	Type       string          `json:"type"`
	Seq        int64           `json:"seq"`
	ResumeID   *string         `json:"resumeId"`
	SDKVersion string          `json:"sdkVersion"`
	Message    json.RawMessage `json:"message"`
	Turn       string          `json:"turn"`
	Tasks      []string        `json:"tasks"`
	MessageID  int64           `json:"messageId"`
	ID         string          `json:"id"`
	ToolName   string          `json:"toolName"`
	Input      json.RawMessage `json:"input"`
	Title      string          `json:"title"`
	Reason     string          `json:"reason"`
	Rule       string          `json:"rule"`
	// Mode is the SDK's permission mode, on state frames. Hosts before
	// Phase 4 send none.
	Mode string `json:"mode"`
	// Suggestions are the SDK's suggested rules on a permission request.
	Suggestions json.RawMessage `json:"suggestions"`
	// Approvals are the GitHub actions a permission request asks to
	// approve, as agent-host's hook resolved them.
	Approvals []approvalAsk `json:"approvals"`
	// A user_action frame's card: what to do and why, the branch to do it
	// on, the commands to run and the outcome the agent expects.
	Why      string   `json:"why"`
	Branch   string   `json:"branch"`
	Commands []string `json:"commands"`
	Expected string   `json:"expected"`
	// Kind is "merge" for an await_merge card, which also names the repo
	// whose pull request from Branch it waits on; "action" (or "", from
	// hosts before merge cards) is a handoff card.
	Kind string `json:"kind"`
	Repo string `json:"repo"`
	// A workspace frame: the thread's repos as agent-host checked them out,
	// and the skills it linked from them.
	Repos  []workspaceRepo  `json:"repos"`
	Skills []workspaceSkill `json:"skills"`
	// A files_result frame answers a files request: its result, or why it
	// has none.
	Result json.RawMessage `json:"result"`
	Error  string          `json:"error"`
}

// Limits on a handoff card, so one cannot fill the transcript.
const (
	maxCardText     = 4000
	maxCardCommands = 30
)

func (f up) validUserAction() bool {
	if f.Seq <= 0 || f.ID == "" || len(f.ID) > 100 || f.Title == "" || len(f.Title) > 200 || f.Why == "" ||
		len(f.Why) > maxCardText || f.Expected == "" || len(f.Expected) > maxCardText || len(f.Branch) > 255 ||
		f.Commands == nil || len(f.Commands) > maxCardCommands {
		return false
	}
	switch f.Kind {
	case "", "action":
	case "merge":
		if f.Repo == "" || len(f.Repo) > 200 || f.Branch == "" {
			return false
		}
	default:
		return false
	}
	for _, c := range f.Commands {
		if c == "" || len(c) > maxCardText {
			return false
		}
	}
	return true
}

// workspaceRepo is one of the thread's repos in the workspace: its directory
// under /workspace, or why it could not be checked out.
type workspaceRepo struct {
	Repo  string `json:"repo"`
	Dir   string `json:"dir"`
	Error string `json:"error"`
}

// workspaceSkill is a skill linked from a repo, by the name the agent calls
// it: the repo's directory, a dash, and the skill's directory.
type workspaceSkill struct {
	Name        string `json:"name"`
	Repo        string `json:"repo"`
	Description string `json:"description"`
}

// Limits on a workspace frame.
const (
	maxWorkspaceRepos  = 100
	maxWorkspaceSkills = 1000
)

func (f up) validWorkspace() bool {
	if f.Seq <= 0 || f.Repos == nil || f.Skills == nil || len(f.Repos) > maxWorkspaceRepos || len(f.Skills) > maxWorkspaceSkills {
		return false
	}
	for _, r := range f.Repos {
		if !fullName.MatchString(r.Repo) || len(r.Dir) > 255 || len(r.Error) > maxCardText || (r.Dir == "") == (r.Error == "") {
			return false
		}
	}
	for _, s := range f.Skills {
		if s.Name == "" || len(s.Name) > 255 || !fullName.MatchString(s.Repo) || len(s.Description) > maxCardText {
			return false
		}
	}
	return true
}

// approvalAsk is one GitHub action a permission card asks about. Repo is
// empty when agent-host could not tell which; such an action gets no grant.
type approvalAsk struct {
	Action  string `json:"action"`
	Repo    string `json:"repo"`
	Target  string `json:"target"`
	Summary string `json:"summary"`
}

var fullName = regexp.MustCompile(`^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$`)

func (a approvalAsk) valid() bool {
	return store.ValidAction(a.Action) && a.Summary != "" && (a.Repo == "" || fullName.MatchString(a.Repo)) && len(a.Target) <= 255
}

// parseUp decodes and checks a frame from agent-host.
func parseUp(raw []byte) (up, error) {
	var f up
	if err := json.Unmarshal(raw, &f); err != nil {
		return f, err
	}
	var ok bool
	switch f.Type {
	case "hello":
		ok = f.SDKVersion != ""
	case "delta":
		ok = isObject(f.Message)
	case "sdk":
		ok = f.Seq > 0 && isObject(f.Message)
	case "state":
		ok = f.Seq > 0 && (f.Turn == "idle" || f.Turn == "running" || f.Turn == "requires_action") && f.Tasks != nil
	case "delivered":
		ok = f.Seq > 0 && f.MessageID > 0
	case "permission_request":
		ok = f.Seq > 0 && f.ID != "" && f.ToolName != "" && isObject(f.Input) && (f.Suggestions == nil || isArray(f.Suggestions))
		for _, a := range f.Approvals {
			ok = ok && a.valid()
		}
	case "user_action":
		ok = f.validUserAction()
	case "workspace":
		ok = f.validWorkspace()
	case "policy_denied":
		ok = f.Seq > 0 && f.ToolName != "" && f.Rule != "" && isObject(f.Input)
	case "error":
		var s string
		ok = f.Seq > 0 && json.Unmarshal(f.Message, &s) == nil
	case "files_result":
		ok = f.ID != "" && (f.Error == "") == isObject(f.Result)
	default:
		return f, fmt.Errorf("unknown frame type %q", f.Type)
	}
	if !ok {
		return f, fmt.Errorf("malformed %s frame", f.Type)
	}
	return f, nil
}

func isObject(raw json.RawMessage) bool {
	var m map[string]json.RawMessage
	return json.Unmarshal(raw, &m) == nil && m != nil
}

func isArray(raw json.RawMessage) bool {
	var a []json.RawMessage
	return json.Unmarshal(raw, &a) == nil && a != nil
}

// errorText is an error frame's message.
func (f up) errorText() string {
	var s string
	_ = json.Unmarshal(f.Message, &s)
	return s
}

// Frames to agent-host.

type welcomeFrame struct {
	Type  string `json:"type"`
	Acked int64  `json:"acked"`
}

type ackFrame struct {
	Type string `json:"type"`
	Seq  int64  `json:"seq"`
}

type userFrame struct {
	Type      string `json:"type"`
	MessageID int64  `json:"messageId"`
	Text      string `json:"text"`
	// Attachments are the files sent with the message, which agent-host
	// fetches from GET /session/attachments/{id}.
	Attachments []attachmentRef `json:"attachments,omitempty"`
}

type attachmentRef struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	MediaType string `json:"mediaType"`
	Size      int    `json:"size"`
}

func newUserFrame(m store.Message) userFrame {
	f := userFrame{Type: "user", MessageID: m.ID, Text: m.Text}
	for _, a := range m.Attachments {
		f.Attachments = append(f.Attachments, attachmentRef{ID: a.ID, Name: a.Name, MediaType: a.MediaType, Size: a.Size})
	}
	return f
}

// filesFrame asks agent-host about its workspace, outside the transcript:
// fs_list a directory, fs_read a file, or git_diff a repo. It answers with a
// files_result frame of the same id.
type filesFrame struct {
	Type string `json:"type"`
	ID   string `json:"id"`
	Op   string `json:"op"`
	Path string `json:"path,omitempty"`
	Repo string `json:"repo,omitempty"`
}

// checkoutFrame names repos (owner/name) for agent-host to check out into the
// workspace. It comes before the user frame that asked for them, and with
// all of the thread's repos after each hello.
type checkoutFrame struct {
	Type  string   `json:"type"`
	Repos []string `json:"repos"`
}

type interruptFrame struct {
	Type string `json:"type"`
}

type newSessionFrame struct {
	Type string `json:"type"`
}

type stopTaskFrame struct {
	Type   string `json:"type"`
	TaskID string `json:"taskId"`
}

// setModelFrame's nil Model returns the session to the default model.
type setModelFrame struct {
	Type  string  `json:"type"`
	Model *string `json:"model"`
}

type setModeFrame struct {
	Type string `json:"type"`
	Mode string `json:"mode"`
}

type permissionDecisionFrame struct {
	Type     string            `json:"type"`
	ID       string            `json:"id"`
	Allow    bool              `json:"allow"`
	Message  string            `json:"message,omitempty"`
	Answers  map[string]string `json:"answers,omitempty"`
	Mode     string            `json:"mode,omitempty"`
	Remember bool              `json:"remember,omitempty"`
}
