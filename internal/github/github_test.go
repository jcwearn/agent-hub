package github

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

var (
	keysOnce sync.Once
	keyA     *rsa.PrivateKey
	keyB     *rsa.PrivateKey
)

func testKeys(t *testing.T) (a, b *rsa.PrivateKey) {
	t.Helper()
	keysOnce.Do(func() {
		var err error
		if keyA, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			panic(err)
		}
		if keyB, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			panic(err)
		}
	})
	return keyA, keyB
}

func writeKey(t *testing.T, path string, k *rsa.PrivateKey, mod time.Time) {
	t.Helper()
	b := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)})
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

// fakeGitHub is the slice of the GitHub API the package uses. It checks the
// App JWT against the public key it is given, and records each token
// request's body.
type fakeGitHub struct {
	t        *testing.T
	pub      *rsa.PublicKey
	now      func() time.Time
	installs int
	repos    int
	// extra serves anything else, with the installation token checked.
	extra http.HandlerFunc

	mu       sync.Mutex
	requests []map[string]any
	minted   int
	failMint bool
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/app/installations":
		if err := f.verifyJWT(auth); err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		var out []map[string]any
		for i := range f.installs {
			out = append(out, map[string]any{"id": 42 + i, "account": map[string]any{"login": "octo"}})
		}
		_ = json.NewEncoder(w).Encode(out)
	case r.Method == http.MethodPost && r.URL.Path == "/app/installations/42/access_tokens":
		if err := f.verifyJWT(auth); err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.failMint {
			http.Error(w, `{"message":"nope"}`, http.StatusUnprocessableEntity)
			return
		}
		f.requests = append(f.requests, body)
		f.minted++
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token":      fmt.Sprintf("ghs_secret%d", f.minted),
			"expires_at": f.now().Add(time.Hour).UTC().Format(time.RFC3339),
		})
	case r.Method == http.MethodGet && r.URL.Path == "/installation/repositories":
		if !strings.HasPrefix(auth, "ghs_secret") {
			http.Error(w, "installation token required", http.StatusUnauthorized)
			return
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		var repos []Repo
		for i := (page - 1) * per; i < min(page*per, f.repos); i++ {
			repos = append(repos, Repo{FullName: fmt.Sprintf("octo/Repo-%d", i), DefaultBranch: "main", Private: i%2 == 0})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"total_count": f.repos, "repositories": repos})
	case f.extra != nil && strings.HasPrefix(auth, "ghs_secret"):
		f.extra(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeGitHub) verifyJWT(tok string) error {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return fmt.Errorf("not a JWT")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(f.pub, crypto.SHA256, sum[:], sig); err != nil {
		return fmt.Errorf("bad signature: %w", err)
	}
	return nil
}

func (f *fakeGitHub) lastRequest() map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[len(f.requests)-1]
}

func (f *fakeGitHub) mints() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.minted
}

type harness struct {
	app     *App
	gh      *fakeGitHub
	keyFile string
	clock   *time.Time
	reg     *prometheus.Registry
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	a, _ := testKeys(t)
	clock := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	h := &harness{clock: &clock, reg: prometheus.NewRegistry()}
	now := func() time.Time { return *h.clock }
	h.gh = &fakeGitHub{t: t, pub: &a.PublicKey, now: now, installs: 1, repos: 3}
	srv := httptest.NewServer(h.gh)
	t.Cleanup(srv.Close)
	h.keyFile = filepath.Join(t.TempDir(), "key.pem")
	writeKey(t, h.keyFile, a, clock.Add(-time.Hour))
	app, err := New(Config{AppID: "1234", KeyFile: h.keyFile, BaseURL: srv.URL, HTTP: srv.Client(), Now: now})
	if err != nil {
		t.Fatal(err)
	}
	h.app = app
	return h
}

func TestJWTClaims(t *testing.T) {
	h := newHarness(t)
	tok, err := h.app.jwt()
	if err != nil {
		t.Fatal(err)
	}
	if err := h.gh.verifyJWT(tok); err != nil {
		t.Fatal(err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.Split(tok, ".")[1])
	if err != nil {
		t.Fatal(err)
	}
	var claims map[string]any
	if err := json.Unmarshal(raw, &claims); err != nil {
		t.Fatal(err)
	}
	now := h.clock.Unix()
	want := map[string]any{"iss": "1234", "iat": float64(now - 60), "exp": float64(now + 540)}
	if !maps.Equal(claims, want) {
		t.Errorf("claims = %v, want %v", claims, want)
	}
}

func TestInstallation(t *testing.T) {
	h := newHarness(t)
	id, owner, err := h.app.Installation(t.Context())
	if err != nil || id != 42 || owner != "octo" {
		t.Fatalf("Installation = %d, %q, %v", id, owner, err)
	}

	for _, n := range []int{0, 2} {
		h := newHarness(t)
		h.gh.installs = n
		if _, _, err := h.app.Installation(t.Context()); err == nil {
			t.Errorf("%d installations: no error", n)
		}
	}
}

func TestInstallationTokenNeedsReposAndPermissions(t *testing.T) {
	h := newHarness(t)
	if _, err := h.app.InstallationToken(t.Context(), nil, Read.permissions()); err == nil {
		t.Error("no repos: no error")
	}
	if _, err := h.app.InstallationToken(t.Context(), []string{"a"}, nil); err == nil {
		t.Error("no permissions: no error")
	}
	if h.gh.mints() != 0 {
		t.Error("a token was minted")
	}
}

func TestTokensNarrowed(t *testing.T) {
	h := newHarness(t)
	tokens := NewTokens(h.app, h.reg)

	if _, err := tokens.For(t.Context(), []string{"octo/Repo-A", "OCTO/b", "octo/repo-a"}, Write); err != nil {
		t.Fatal(err)
	}
	body := h.gh.lastRequest()
	if got := fmt.Sprint(body["repositories"]); got != "[b repo-a]" {
		t.Errorf("repositories = %s, want [b repo-a]", got)
	}
	perms := body["permissions"].(map[string]any)
	if perms["contents"] != "write" || perms["workflows"] != "write" || perms["administration"] != nil {
		t.Errorf("write permissions = %v", perms)
	}

	if _, err := tokens.For(t.Context(), []string{"octo/b"}, Read); err != nil {
		t.Fatal(err)
	}
	perms = h.gh.lastRequest()["permissions"].(map[string]any)
	for k, v := range perms {
		if v != "read" {
			t.Errorf("read token asks for %s: %v", k, v)
		}
	}
	if _, ok := perms["workflows"]; ok {
		t.Error("read token asks for workflows")
	}
}

func TestTokensRefuseOtherOwnersAndNoRepos(t *testing.T) {
	h := newHarness(t)
	tokens := NewTokens(h.app, h.reg)
	for _, repos := range [][]string{nil, {"someone/else"}, {"octo"}, {"octo/"}, {"octo/a", "evil/b"}} {
		if _, err := tokens.For(t.Context(), repos, Read); err == nil {
			t.Errorf("For(%q): no error", repos)
		}
	}
	if h.gh.mints() != 0 {
		t.Errorf("minted %d tokens", h.gh.mints())
	}
}

func TestTokensCached(t *testing.T) {
	h := newHarness(t)
	tokens := NewTokens(h.app, h.reg)
	get := func(access Access) string {
		t.Helper()
		tok, err := tokens.For(t.Context(), []string{"octo/a"}, access)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}

	first := get(Read)
	if again := get(Read); again != first || h.gh.mints() != 1 {
		t.Fatalf("second call: %q after %q, %d mints; want the cached token", again, first, h.gh.mints())
	}
	if w := get(Write); w == first || h.gh.mints() != 2 {
		t.Errorf("write access reused the read token")
	}

	// 54 minutes in, the token has 6 left: still handed out.
	*h.clock = h.clock.Add(54 * time.Minute)
	if get(Read) != first {
		t.Error("replaced a token with 6 minutes left")
	}
	// 56 minutes in, 4 left: replaced.
	*h.clock = h.clock.Add(2 * time.Minute)
	if get(Read) == first {
		t.Error("handed out a token with 4 minutes left")
	}
}

func TestTokensMintFailure(t *testing.T) {
	h := newHarness(t)
	h.gh.failMint = true
	tokens := NewTokens(h.app, h.reg)
	if _, err := tokens.For(t.Context(), []string{"octo/a"}, Read); err == nil || !strings.Contains(err.Error(), "422") {
		t.Errorf("err = %v, want GitHub's 422", err)
	}
}

func TestRegistryRefresh(t *testing.T) {
	h := newHarness(t)
	h.gh.repos = 230
	r := NewRegistry(h.app, h.reg)
	if r.Loaded() {
		t.Fatal("loaded before a refresh")
	}
	if _, ok := r.Lookup("octo/repo-1"); ok {
		t.Fatal("lookup before a refresh succeeded")
	}
	if err := r.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !r.Loaded() || r.Len() != 230 || len(r.Names()) != 230 {
		t.Fatalf("after refresh: loaded %v, %d repos", r.Loaded(), r.Len())
	}
	repo, ok := r.Lookup("OCTO/repo-229")
	if !ok || repo.FullName != "octo/Repo-229" || repo.DefaultBranch != "main" {
		t.Errorf("Lookup = %+v, %v", repo, ok)
	}
	if _, ok := r.Lookup("octo/repo-230"); ok {
		t.Error("found a repo the App is not installed on")
	}
	if list := r.List(); len(list) != 230 || list[0].FullName != "octo/Repo-0" || list[1].FullName != "octo/Repo-1" {
		t.Errorf("List starts %+v", list[:2])
	}
	if repo, ok := r.Resolve("REPO-12"); !ok || repo.FullName != "octo/Repo-12" {
		t.Errorf("Resolve by name = %+v, %v", repo, ok)
	}
	if _, ok := r.Resolve("repo-999"); ok {
		t.Error("resolved a repo the App is not installed on")
	}

	// The listing token can read metadata and nothing else.
	body := h.gh.lastRequest()
	if _, ok := body["repositories"]; ok {
		t.Errorf("listing token was narrowed to repos: %v", body)
	}
	if perms := body["permissions"].(map[string]any); len(perms) != 1 || perms["metadata"] != "read" {
		t.Errorf("listing token permissions = %v", perms)
	}

	// A failed refresh keeps the last list.
	h.gh.failMint = true
	if err := r.Refresh(t.Context()); err == nil {
		t.Error("failed refresh: no error")
	}
	if r.Len() != 230 {
		t.Errorf("after a failed refresh: %d repos", r.Len())
	}
}

func TestKeyReload(t *testing.T) {
	h := newHarness(t)
	_, b := testKeys(t)
	writeKey(t, h.keyFile, b, h.clock.Add(-time.Minute))
	tok, err := h.app.jwt()
	if err != nil {
		t.Fatal(err)
	}
	if err := (&fakeGitHub{pub: &b.PublicKey}).verifyJWT(tok); err != nil {
		t.Errorf("JWT not signed with the new key: %v", err)
	}

	// While the file is missing, the last key is used.
	if err := os.Remove(h.keyFile); err != nil {
		t.Fatal(err)
	}
	if _, err := h.app.jwt(); err != nil {
		t.Errorf("missing key file after a good read: %v", err)
	}
}

func TestNewNeedsAKey(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.pem")
	if err := os.WriteFile(bad, []byte("not a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, cfg := range map[string]Config{
		"no app id":   {KeyFile: bad},
		"no key file": {AppID: "1"},
		"missing":     {AppID: "1", KeyFile: filepath.Join(dir, "missing.pem")},
		"not PEM":     {AppID: "1", KeyFile: bad},
	} {
		if _, err := New(cfg); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestLogsHoldNoSecrets(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	h := newHarness(t)
	_, b := testKeys(t)
	writeKey(t, h.keyFile, b, h.clock.Add(-time.Minute))
	h.gh.pub = &b.PublicKey
	r := NewRegistry(h.app, h.reg)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		r.Run(ctx, time.Hour)
		close(done)
	}()
	for !r.Loaded() {
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	h.gh.failMint = true
	_ = r.Refresh(t.Context())

	out := logs.String()
	for _, secret := range []string{"ghs_secret", "PRIVATE KEY", "Bearer"} {
		if strings.Contains(out, secret) {
			t.Errorf("logs contain %q:\n%s", secret, out)
		}
	}
	if !strings.Contains(out, "GitHub App key reloaded") || !strings.Contains(out, "GitHub registry refreshed") {
		t.Errorf("expected log lines missing:\n%s", out)
	}
}

func TestRegistryResolveAmbiguous(t *testing.T) {
	r := &Registry{repos: map[string]Repo{
		"octo/app":  {FullName: "octo/app"},
		"other/app": {FullName: "other/app"},
		"octo/docs": {FullName: "octo/docs"},
	}, loaded: true}
	if _, ok := r.Resolve("app"); ok {
		t.Error("resolved a name two owners share")
	}
	if repo, ok := r.Resolve("other/APP"); !ok || repo.FullName != "other/app" {
		t.Errorf("Resolve by full name = %+v, %v", repo, ok)
	}
	if repo, ok := r.Resolve("docs"); !ok || repo.FullName != "octo/docs" {
		t.Errorf("Resolve(docs) = %+v, %v", repo, ok)
	}
}
