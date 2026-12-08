package server

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jcwearn/agent-hub/internal/relay"
)

func TestFiles(t *testing.T) {
	r := newChatRig(t)
	r.relay.FilesTimeout = 500 * time.Millisecond

	// No live session: 409.
	if code, body := r.call(t, http.MethodGet, "/files?path=app", ""); code != http.StatusConflict ||
		!strings.Contains(body, "start the session") {
		t.Fatalf("no session = %d %s", code, body)
	}
	// Bad requests never reach the host.
	for _, suffix := range []string{"/repos/..%2F..%2Fetc/diff", "/repos/a%20b/diff", "/files/content"} {
		if code, body := r.call(t, http.MethodGet, suffix, ""); code != http.StatusBadRequest {
			t.Errorf("%s = %d %s", suffix, code, body)
		}
	}

	if _, err := r.sessions.Ensure(t.Context(), r.thread.ID, "me"); err != nil {
		t.Fatal(err)
	}
	h := r.connect(t, 0)

	type answer struct {
		code int
		body string
	}
	ask := func(suffix string) <-chan answer {
		ch := make(chan answer, 1)
		go func() {
			code, body := r.call(t, http.MethodGet, suffix, "")
			ch <- answer{code, body}
		}()
		return ch
	}

	// A listing: the frame names the op and path; the result passes through.
	got := ask("/files?path=app%2Fsrc")
	f := h.read(t)
	if f["type"] != "files" || f["op"] != relay.FilesList || f["path"] != "app/src" || f["id"] == "" {
		t.Fatalf("frame = %v", f)
	}
	h.write(t, map[string]any{"type": "files_result", "id": f["id"],
		"result": map[string]any{"path": "app/src", "entries": []any{}}})
	if a := <-got; a.code != http.StatusOK || a.body != `{"entries":[],"path":"app/src"}` {
		t.Errorf("list = %d %s", a.code, a.body)
	}

	// The host refuses: 422 with its reason.
	got = ask("/files/content?path=..%2Fetc%2Fpasswd")
	f = h.read(t)
	if f["op"] != relay.FilesRead {
		t.Fatalf("frame = %v", f)
	}
	h.write(t, map[string]any{"type": "files_result", "id": f["id"], "error": "../etc/passwd is outside the workspace"})
	if a := <-got; a.code != http.StatusUnprocessableEntity || !strings.Contains(a.body, "outside the workspace") {
		t.Errorf("refused = %d %s", a.code, a.body)
	}

	// A diff names the repo's directory. An answer to an unknown id is
	// ignored; no answer in time is 504.
	got = ask("/repos/app/diff")
	f = h.read(t)
	if f["op"] != relay.FilesDiff || f["repo"] != "app" {
		t.Fatalf("frame = %v", f)
	}
	h.write(t, map[string]any{"type": "files_result", "id": "someone-else", "result": map[string]any{}})
	if a := <-got; a.code != http.StatusGatewayTimeout {
		t.Errorf("timeout = %d %s", a.code, a.body)
	}

	// The host goes away mid-request: 409.
	got = ask("/files?path=")
	h.read(t)
	h.close()
	if a := <-got; a.code != http.StatusConflict {
		t.Errorf("disconnected = %d %s", a.code, a.body)
	}
}
