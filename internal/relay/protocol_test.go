package relay

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

func fixtures(t *testing.T, name string) []json.RawMessage {
	t.Helper()
	raw, err := os.ReadFile("../../testdata/protocol/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var frames []json.RawMessage
	if err := json.Unmarshal(raw, &frames); err != nil {
		t.Fatal(err)
	}
	return frames
}

// Every frame agent-host may send parses.
func TestUpFixturesParse(t *testing.T) {
	for _, raw := range fixtures(t, "up.json") {
		f, err := parseUp(raw)
		if err != nil {
			t.Errorf("%s: %v", raw, err)
		}
		if f.Type == "error" && f.errorText() != "the SDK session ended" {
			t.Errorf("error text = %q", f.errorText())
		}
	}
	for _, raw := range []string{
		`{"type":"sdk","message":{}}`,
		`{"type":"sdk","seq":1,"message":"text"}`,
		`{"type":"state","seq":1,"turn":"busy","tasks":[]}`,
		`{"type":"state","seq":1,"turn":"idle"}`,
		`{"type":"delivered","seq":1}`,
		`{"type":"permission_request","seq":1,"id":"x","toolName":"Bash","input":"rm"}`,
		`{"type":"permission_request","seq":1,"id":"x","toolName":"Bash","input":{},"suggestions":{}}`,
		`{"type":"permission_request","seq":1,"id":"x","toolName":"Bash","input":{},"approvals":[{"action":"merge","repo":"o/r","summary":"s"}]}`,
		`{"type":"permission_request","seq":1,"id":"x","toolName":"Bash","input":{},"approvals":[{"action":"push","repo":"o/r/x","summary":"s"}]}`,
		`{"type":"permission_request","seq":1,"id":"x","toolName":"Bash","input":{},"approvals":[{"action":"push","repo":"o/r"}]}`,
		`{"type":"error","seq":1,"message":{}}`,
		`{"type":"policy_denied","seq":1,"toolName":"Bash","input":{}}`,
		`{"type":"policy_denied","seq":1,"toolName":"Bash","rule":"x","input":"rm"}`,
		`{"type":"user_action","seq":1,"id":"x","title":"t","why":"w","expected":"e"}`,
		`{"type":"user_action","seq":1,"id":"x","title":"","why":"w","commands":[],"expected":"e"}`,
		`{"type":"user_action","seq":1,"id":"x","title":"t","why":"w","commands":[""],"expected":"e"}`,
		`{"type":"user_action","seq":1,"id":"x","title":"t","why":"w","commands":[],"expected":"e","kind":"other"}`,
		`{"type":"user_action","seq":1,"id":"x","title":"t","why":"w","commands":[],"expected":"e","kind":"merge","branch":"b"}`,
		`{"type":"user_action","seq":1,"id":"x","title":"t","why":"w","commands":[],"expected":"e","kind":"merge","repo":"o/r"}`,
		`{"type":"workspace","seq":1,"repos":[]}`,
		`{"type":"workspace","seq":1,"repos":[{"repo":"app","dir":"app","error":""}],"skills":[]}`,
		`{"type":"workspace","seq":1,"repos":[{"repo":"o/app","dir":"","error":""}],"skills":[]}`,
		`{"type":"workspace","seq":1,"repos":[{"repo":"o/app","dir":"app","error":"x"}],"skills":[]}`,
		`{"type":"workspace","seq":1,"repos":[],"skills":[{"name":"","repo":"o/app","description":""}]}`,
		`{"type":"files_result","result":{}}`,
		`{"type":"files_result","id":"f","result":{},"error":"x"}`,
		`{"type":"files_result","id":"f"}`,
		`{"type":"hello"}`,
		`{"type":"goodbye"}`,
	} {
		if _, err := parseUp([]byte(raw)); err == nil {
			t.Errorf("%s parsed", raw)
		}
	}
}

// The frames the controller sends are exactly those agent-host's parser is
// tested against.
func TestDownFramesMatchFixtures(t *testing.T) {
	model := "claude-opus-5-5"
	ours := []any{
		welcomeFrame{Type: "welcome", Acked: 0},
		ackFrame{Type: "ack", Seq: 7},
		userFrame{Type: "user", MessageID: 42, Text: "Fix the failing test"},
		interruptFrame{Type: "interrupt"},
		newSessionFrame{Type: "new_session"},
		stopTaskFrame{Type: "stop_task", TaskID: "task-1"},
		setModelFrame{Type: "set_model", Model: &model},
		setModelFrame{Type: "set_model"},
		setModeFrame{Type: "set_mode", Mode: "plan"},
		permissionDecisionFrame{Type: "permission_decision", ID: "0d6f3f8e-51a7-4b9e-8c33-2f1d0a9e7b64", Message: "Not that one"},
		permissionDecisionFrame{Type: "permission_decision", ID: "0d6f3f8e-51a7-4b9e-8c33-2f1d0a9e7b64", Allow: true},
		permissionDecisionFrame{Type: "permission_decision", ID: "5b2e9c1a-7d4f-4a3b-9e8c-0f1a2b3c4d5e", Allow: true,
			Answers: map[string]string{"Which library should we use?": "date-fns"}},
		permissionDecisionFrame{Type: "permission_decision", ID: "9c8b7a6d-5e4f-4321-8a9b-0c1d2e3f4a5b", Allow: true, Mode: "acceptEdits"},
		permissionDecisionFrame{Type: "permission_decision", ID: "0d6f3f8e-51a7-4b9e-8c33-2f1d0a9e7b64", Allow: true, Remember: true},
		checkoutFrame{Type: "checkout", Repos: []string{"octo/app", "octo/infra"}},
		userFrame{Type: "user", MessageID: 43, Text: "What is wrong here?", Attachments: []attachmentRef{
			{ID: 7, Name: "error.png", MediaType: "image/png", Size: 48213},
			{ID: 8, Name: "build.log", MediaType: "text/plain", Size: 1200},
		}},
		filesFrame{Type: "files", ID: "f1", Op: FilesList, Path: "app"},
		filesFrame{Type: "files", ID: "f3", Op: FilesDiff, Repo: "app"},
	}
	var want []map[string]any
	for _, raw := range fixtures(t, "down.json") {
		var f map[string]any
		_ = json.Unmarshal(raw, &f)
		want = append(want, f)
	}
	if len(ours) != len(want) {
		t.Fatalf("%d frames, %d fixtures", len(ours), len(want))
	}
	for i, f := range ours {
		raw, _ := json.Marshal(f)
		var got map[string]any
		_ = json.Unmarshal(raw, &got)
		if !reflect.DeepEqual(got, want[i]) {
			t.Errorf("frame %d = %s, fixture %v", i, raw, want[i])
		}
	}
}

func TestCapPayload(t *testing.T) {
	small := json.RawMessage(`{"type":"user"}`)
	if got := capPayload(small); string(got) != string(small) {
		t.Errorf("small payload changed: %s", got)
	}
	big := json.RawMessage(`{"type":"user","uuid":"u1","message":"` + strings.Repeat("x", maxPayload) + `"}`)
	var marker map[string]any
	if err := json.Unmarshal(capPayload(big), &marker); err != nil {
		t.Fatal(err)
	}
	if marker["type"] != "user" || marker["uuid"] != "u1" || marker["truncated"] != true || int(marker["bytes"].(float64)) != len(big) {
		t.Errorf("marker = %v", marker)
	}
}
