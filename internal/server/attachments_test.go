package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/jcwearn/agent-hub/internal/store"
)

// A 1x1 PNG.
var pngBytes = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89" +
	"\x00\x00\x00\rIDATx\x9cc\xf8\x0f\x00\x00\x01\x01\x00\x05\x18\xd8N\x00\x00\x00\x00IEND\xaeB`\x82")

func (r *chatRig) upload(t *testing.T, threadID int64, name, declared string, data []byte) (code int, a store.Attachment, raw string) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	h := make(map[string][]string)
	h["Content-Disposition"] = []string{fmt.Sprintf(`form-data; name="file"; filename=%q`, name)}
	h["Content-Type"] = []string{declared}
	part, _ := mw.CreatePart(h)
	_, _ = part.Write(data)
	_ = mw.Close()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost,
		fmt.Sprintf("%s/api/threads/%d/attachments", r.ui, threadID), &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(b, &a)
	return resp.StatusCode, a, string(b)
}

func TestAttachments(t *testing.T) {
	r := newChatRig(t)
	ctx := t.Context()

	// The type comes from the bytes: a script called a PNG is a file.
	code, img, body := r.upload(t, r.thread.ID, "../../shot.png", "image/png", pngBytes)
	if code != http.StatusCreated || img.MediaType != "image/png" || img.Name != "shot.png" || img.Size != len(pngBytes) {
		t.Fatalf("image = %d %s", code, body)
	}
	_, fake, _ := r.upload(t, r.thread.ID, "x.png", "image/png", []byte("<script>alert(1)</script>"))
	if fake.MediaType != "text/plain" {
		t.Errorf("a fake PNG is %q", fake.MediaType)
	}
	_, log, _ := r.upload(t, r.thread.ID, "build.log", "text/plain", []byte("error: boom\n"))

	// The caps.
	if code, _, body := r.upload(t, r.thread.ID, "big.bin", "application/octet-stream", make([]byte, store.MaxAttachmentSize+1)); code != http.StatusRequestEntityTooLarge {
		t.Errorf("too big = %d %s", code, body)
	}
	if code, _, _ := r.upload(t, r.thread.ID, "empty", "text/plain", nil); code != http.StatusUnprocessableEntity {
		t.Errorf("empty = %d", code)
	}

	// Served back: an image inline, anything else as a download.
	get := func(id int64) (int, http.Header) {
		resp, err := http.Get(fmt.Sprintf("%s/attachments/%d", r.path(""), id))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode, resp.Header
	}
	if code, h := get(img.ID); code != http.StatusOK || h.Get("Content-Type") != "image/png" ||
		!strings.HasPrefix(h.Get("Content-Disposition"), "inline") {
		t.Errorf("image served as %d %v", code, h)
	}
	if _, h := get(fake.ID); !strings.HasPrefix(h.Get("Content-Disposition"), "attachment") {
		t.Errorf("a file served as %v", h)
	}

	// Another thread cannot read them or send them.
	other, err := r.st.CreateThread(ctx, "other", "me")
	if err != nil {
		t.Fatal(err)
	}
	resp, _ := http.Get(fmt.Sprintf("%s/api/threads/%d/attachments/%d", r.ui, other.ID, img.ID))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("another thread's attachment = %d", resp.StatusCode)
	}
	msgPath := fmt.Sprintf("/api/threads/%d/messages", other.ID)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, r.ui+msgPath,
		strings.NewReader(fmt.Sprintf(`{"clientId":"77777777-7777-4777-8777-777777777777","text":"","attachments":[%d]}`, img.ID)))
	req.Header.Set("Content-Type", "application/json")
	resp, _ = http.DefaultClient.Do(req)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("sent from another thread = %d", resp.StatusCode)
	}

	// Sent with a message: the host is told, and fetches them with its token.
	msg := fmt.Sprintf(`{"clientId":"88888888-8888-4888-8888-888888888888","text":"why?","attachments":[%d,%d]}`, img.ID, log.ID)
	if code, body := r.call(t, http.MethodPost, "/messages", msg); code != http.StatusAccepted {
		t.Fatalf("message = %d %s", code, body)
	}
	h := r.connect(t, 0)
	f := h.read(t)
	atts, _ := f["attachments"].([]any)
	if f["type"] != "user" || len(atts) != 2 {
		t.Fatalf("frame = %v", f)
	}
	first := atts[0].(map[string]any)
	if first["name"] != "shot.png" || first["mediaType"] != "image/png" || first["data"] != nil {
		t.Errorf("first ref = %v", first)
	}
	fetch := func(id int64) (int, []byte) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/session/attachments/%d", r.host, id), http.NoBody)
		req.Header.Set("Authorization", "Bearer "+hostToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}
	if code, b := fetch(img.ID); code != http.StatusOK || !bytes.Equal(b, pngBytes) {
		t.Errorf("host fetch = %d, %d bytes", code, len(b))
	}
	elsewhere, _ := r.st.CreateAttachment(ctx, other.ID, "x.txt", "text/plain", []byte("secret"), "me")
	if code, _ := fetch(elsewhere.ID); code != http.StatusNotFound {
		t.Errorf("host fetched another thread's attachment: %d", code)
	}
	req, _ = http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/session/attachments/%d", r.host, img.ID), http.NoBody)
	resp, _ = http.DefaultClient.Do(req)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("no token = %d", resp.StatusCode)
	}
}

func TestAttachmentName(t *testing.T) {
	for in, want := range map[string]string{
		"a.png":                           "a.png",
		"../../etc/passwd":                "passwd",
		`C:\Users\me\x.txt`:               "x.txt",
		"..":                              "file",
		"":                                "file",
		"bad\x00\nname.txt":               "badname.txt",
		strings.Repeat("a", 300) + ".txt": strings.Repeat("a", 196) + ".txt",
	} {
		if got := attachmentName(in); got != want {
			t.Errorf("attachmentName(%q) = %q, want %q", in, got, want)
		}
	}
}
