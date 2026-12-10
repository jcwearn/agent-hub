package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jcwearn/agent-hub/internal/store"
)

// fakeStore keeps threads in memory, applying the same title rules as the
// real store through the errors it returns.
type fakeStore struct {
	threads []store.Thread
	pingErr error
}

func (f *fakeStore) Ping(context.Context) error { return f.pingErr }

func (f *fakeStore) CreateThread(_ context.Context, title, createdBy string) (store.Thread, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		title = store.DefaultTitle
	}
	if len(title) > store.MaxTitleLen {
		return store.Thread{}, store.ErrInvalidTitle
	}
	t := store.Thread{ID: int64(len(f.threads) + 1), Title: title, CreatedBy: createdBy, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	f.threads = append(f.threads, t)
	return t, nil
}

func (f *fakeStore) Thread(_ context.Context, id int64) (store.Thread, error) {
	for _, t := range f.threads {
		if t.ID == id {
			return t, nil
		}
	}
	return store.Thread{}, store.ErrNotFound
}

func (f *fakeStore) Threads(context.Context) ([]store.Thread, error) {
	return append([]store.Thread{}, f.threads...), nil
}

func (f *fakeStore) RenameThread(_ context.Context, id int64, title string) (store.Thread, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return store.Thread{}, store.ErrInvalidTitle
	}
	for i := range f.threads {
		if f.threads[i].ID == id {
			f.threads[i].Title = title
			return f.threads[i], nil
		}
	}
	return store.Thread{}, store.ErrNotFound
}

var testUI = fstest.MapFS{
	"index.html":           {Data: []byte("<!doctype html><title>agent-hub</title>")},
	"assets/index-ab12.js": {Data: []byte("console.log(1)")},
	"favicon.svg":          {Data: []byte("<svg/>")},
	"manifest.json":        {Data: []byte(`{"name":"agent-hub"}`)},
}

var authed = Options{AuthHeader: "X-Auth-Email", AllowedUsers: []string{"Me@Example.com"}}

func do(t *testing.T, h http.Handler, method, target, body string, header map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, r)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

var me = map[string]string{"X-Auth-Email": "me@example.com"}

func TestAuth(t *testing.T) {
	tests := []struct {
		name   string
		opts   Options
		path   string
		header map[string]string
		want   int
	}{
		{"allowlisted user, case-insensitive", authed, "/api/threads", me, http.StatusOK},
		{"no header", authed, "/api/threads", nil, http.StatusForbidden},
		{"someone else", authed, "/api/threads", map[string]string{"X-Auth-Email": "other@example.com"}, http.StatusForbidden},
		{"the SPA is guarded too", authed, "/", nil, http.StatusForbidden},
		{"healthz open", authed, "/healthz", nil, http.StatusOK},
		{"readyz open", authed, "/readyz", nil, http.StatusOK},
		{"locked refuses everyone", Options{Locked: true}, "/api/threads", me, http.StatusServiceUnavailable},
		{"locked keeps health open", Options{Locked: true}, "/healthz", nil, http.StatusOK},
		{"auth off admits anyone", Options{}, "/api/threads", nil, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := New(&fakeStore{}, tt.opts, testUI).Handler()
			if got := do(t, h, http.MethodGet, tt.path, "", tt.header).Code; got != tt.want {
				t.Errorf("status = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestReadyzReportsDatabase(t *testing.T) {
	h := New(&fakeStore{pingErr: errors.New("down")}, authed, testUI).Handler()
	if got := do(t, h, http.MethodGet, "/readyz", "", nil).Code; got != http.StatusServiceUnavailable {
		t.Errorf("readyz with the database down = %d, want 503", got)
	}
	if got := do(t, h, http.MethodGet, "/healthz", "", nil).Code; got != http.StatusOK {
		t.Errorf("healthz with the database down = %d, want 200", got)
	}
}

func TestThreadAPI(t *testing.T) {
	st := &fakeStore{}
	h := New(st, authed, testUI).Handler()

	rec := do(t, h, http.MethodPost, "/api/threads", `{"title":"Bump flux"}`, me)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	var created store.Thread
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Title != "Bump flux" || created.CreatedBy != "me@example.com" {
		t.Errorf("created = %+v; createdBy must be the header's user", created)
	}

	rec = do(t, h, http.MethodGet, "/api/threads", "", me)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"threads":[{"id":1,"title":"Bump flux"`) {
		t.Errorf("list = %d %s", rec.Code, rec.Body)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("API Cache-Control = %q, want no-store", cc)
	}

	rec = do(t, h, http.MethodPatch, "/api/threads/1", `{"title":"Renamed"}`, me)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"title":"Renamed"`) {
		t.Errorf("rename = %d %s", rec.Code, rec.Body)
	}

	rec = do(t, h, http.MethodGet, "/api/threads/1", "", me)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"title":"Renamed"`) {
		t.Errorf("get = %d %s", rec.Code, rec.Body)
	}
}

func TestMe(t *testing.T) {
	opts := authed
	opts.VaultURL = "https://vault.example.com"
	rec := do(t, New(&fakeStore{}, opts, testUI).Handler(), http.MethodGet, "/api/me", "", me)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"user":"me@example.com","vaultUrl":"https://vault.example.com"}` {
		t.Errorf("me = %d %s", rec.Code, rec.Body)
	}
}

func TestThreadAPIErrors(t *testing.T) {
	st := &fakeStore{}
	h := New(st, authed, testUI).Handler()
	if _, err := st.CreateThread(t.Context(), "one", "me@example.com"); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name, method, path, body string
		want                     int
	}{
		{"get missing", http.MethodGet, "/api/threads/99", "", http.StatusNotFound},
		{"get non-numeric", http.MethodGet, "/api/threads/abc", "", http.StatusNotFound},
		{"rename missing", http.MethodPatch, "/api/threads/99", `{"title":"x"}`, http.StatusNotFound},
		{"rename blank", http.MethodPatch, "/api/threads/1", `{"title":"  "}`, http.StatusUnprocessableEntity},
		{"create too long", http.MethodPost, "/api/threads", `{"title":"` + strings.Repeat("x", 201) + `"}`, http.StatusUnprocessableEntity},
		{"malformed JSON", http.MethodPost, "/api/threads", `{"title":`, http.StatusBadRequest},
		{"unknown field", http.MethodPost, "/api/threads", `{"name":"x"}`, http.StatusBadRequest},
		{"unknown endpoint", http.MethodGet, "/api/nope", "", http.StatusNotFound},
		{"unrouted method", http.MethodDelete, "/api/threads/1", "", http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, h, tt.method, tt.path, tt.body, me)
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d (%s)", rec.Code, tt.want, rec.Body)
			}
		})
	}
}

func TestCrossOriginWritesRefused(t *testing.T) {
	h := New(&fakeStore{}, authed, testUI).Handler()
	header := map[string]string{"X-Auth-Email": "me@example.com", "Sec-Fetch-Site": "cross-site"}
	if got := do(t, h, http.MethodPost, "/api/threads", `{"title":"x"}`, header).Code; got != http.StatusForbidden {
		t.Errorf("cross-site POST = %d, want 403", got)
	}
}

func TestSPA(t *testing.T) {
	h := New(&fakeStore{}, authed, testUI).Handler()

	tests := []struct {
		path, wantBody, wantCache string
		want                      int
	}{
		{"/", "<title>agent-hub</title>", "no-cache", http.StatusOK},
		{"/t/12", "<title>agent-hub</title>", "no-cache", http.StatusOK},
		{"/index.html", "<title>agent-hub</title>", "no-cache", http.StatusOK},
		{"/assets/index-ab12.js", "console.log(1)", "public, max-age=31536000, immutable", http.StatusOK},
		{"/favicon.svg", "<svg/>", "", http.StatusOK},
		{"/assets/gone-0000.js", "", "", http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			rec := do(t, h, http.MethodGet, tt.path, "", me)
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d", rec.Code, tt.want)
			}
			if !strings.Contains(rec.Body.String(), tt.wantBody) {
				t.Errorf("body = %q, want it to contain %q", rec.Body, tt.wantBody)
			}
			if got := rec.Header().Get("Cache-Control"); got != tt.wantCache {
				t.Errorf("Cache-Control = %q, want %q", got, tt.wantCache)
			}
			// The composer previews a picked image from a blob: URL.
			if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "img-src 'self' data: blob:;") {
				t.Errorf("Content-Security-Policy = %q, want img-src to allow blob:", csp)
			}
		})
	}
}

// The install manifest must come back as JSON: under nosniff a browser
// refuses one served as text/plain, and Go's file server knows .json (not
// .webmanifest).
func TestSPAManifest(t *testing.T) {
	h := New(&fakeStore{}, authed, testUI).Handler()
	rec := do(t, h, http.MethodGet, "/manifest.json", "", me)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("manifest = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}

func TestSPANotBuilt(t *testing.T) {
	h := New(&fakeStore{}, authed, fstest.MapFS{".gitkeep": {}}).Handler()
	rec := do(t, h, http.MethodGet, "/", "", me)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "npm run build") {
		t.Errorf("unbuilt UI = %d %q", rec.Code, rec.Body)
	}
}

func TestSPARefusesWrites(t *testing.T) {
	h := New(&fakeStore{}, authed, testUI).Handler()
	if got := do(t, h, http.MethodPost, "/t/1", "", me).Code; got != http.StatusMethodNotAllowed {
		t.Errorf("POST to an SPA route = %d, want 405", got)
	}
}
