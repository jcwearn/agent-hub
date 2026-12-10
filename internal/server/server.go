// Package server is the controller's HTTP surface: the JSON API the SPA
// calls, the SPA itself, and the kubelet's health checks.
package server

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jcwearn/agent-hub/internal/store"
)

// Store is what the server needs from the database.
type Store interface {
	Ping(ctx context.Context) error
	CreateThread(ctx context.Context, title, createdBy string) (store.Thread, error)
	Thread(ctx context.Context, id int64) (store.Thread, error)
	Threads(ctx context.Context) ([]store.Thread, error)
	RenameThread(ctx context.Context, id int64, title string) (store.Thread, error)
}

// Options configures the server.
type Options struct {
	// AuthHeader names the header the authenticating proxy in front of the
	// UI sets to the signed-in user (X-Auth-Email). Empty turns
	// authentication off, which only local development should do.
	AuthHeader string
	// AllowedUsers are the users admitted, matched case-insensitively.
	AllowedUsers []string
	// Locked refuses every request but the health checks: authentication is
	// not configured, and an open UI was not asked for.
	Locked bool
	// Chat serves the chat API. Nil when sessions are off: the chat
	// endpoints then answer 503.
	Chat *Chat
	// VaultURL is the Bitwarden web vault secret cards link to (https).
	VaultURL string
}

// Server holds the HTTP handlers.
type Server struct {
	store Store
	opts  Options
	ui    fs.FS
}

// New returns a Server backed by st, serving the built SPA from ui (the
// contents of web/dist).
func New(st Store, opts Options, ui fs.FS) *Server {
	return &Server{store: st, opts: opts, ui: ui}
}

// Handler is the whole HTTP surface.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /readyz", s.readyz)

	mux.HandleFunc("GET /api/me", s.me)
	mux.HandleFunc("GET /api/threads", s.listThreads)
	mux.HandleFunc("POST /api/threads", s.createThread)
	mux.HandleFunc("GET /api/threads/{id}", s.getThread)
	mux.HandleFunc("PATCH /api/threads/{id}", s.renameThread)
	s.chatRoutes(mux)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "no such endpoint")
	})

	mux.Handle("/", s.spa())

	return securityHeaders(s.auth(http.NewCrossOriginProtection().Handler(mux)))
}

// contentSecurityPolicy keeps every page to this origin. Inline styles are
// allowed because Radix's scroll lock injects a <style> element; no script is
// ever inline.
// img-src allows blob: for the composer's previews of picked images, which
// are object URLs of local files.
const contentSecurityPolicy = "default-src 'self'; img-src 'self' data: blob:; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

type userKey struct{}

// localUser is who made a change when authentication is off.
const localUser = "local"

// userFrom returns the signed-in user the auth middleware recorded.
func userFrom(ctx context.Context) string {
	if u, ok := ctx.Value(userKey{}).(string); ok {
		return u
	}
	return localUser
}

// auth admits only allowlisted users, as named by the proxy's header. The
// NetworkPolicy lets only the proxy reach this port, and the proxy overwrites
// the header, so a client cannot supply its own. Health checks come from the
// kubelet, not through the proxy, and stay open. Every change is logged with
// who made it.
func (s *Server) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			next.ServeHTTP(w, r)
			return
		}
		if s.opts.Locked {
			http.Error(w, "agent-hub is locked: authentication is not configured. Set AUTH_HEADER and ALLOWED_USERS "+
				"(or INSECURE_NO_AUTH=true to leave it open) on the controller.", http.StatusServiceUnavailable)
			return
		}
		user := localUser
		if s.opts.AuthHeader != "" {
			user = strings.TrimSpace(r.Header.Get(s.opts.AuthHeader))
			if user == "" || !slices.ContainsFunc(s.opts.AllowedUsers, func(u string) bool { return strings.EqualFold(u, user) }) {
				slog.Warn("request refused", "user", user, "method", r.Method, "path", r.URL.Path)
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			slog.Info("change", "user", user, "method", r.Method, "path", r.URL.Path)
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, user)))
	})
}

// readyz checks the database: an outage there takes the pod out of the
// Service, but liveness stays green so it is not restarted for it.
func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		http.Error(w, "database unavailable", http.StatusServiceUnavailable)
		return
	}
	_, _ = w.Write([]byte("ok"))
}

// Run serves Handler on addr until ctx is cancelled.
func (s *Server) Run(ctx context.Context, addr string) error {
	return Serve(ctx, "ui", addr, s.Handler())
}

// Serve serves h on addr until ctx is cancelled, then shuts down gracefully.
// name labels its log lines. The write timeout is left unset: SSE and
// WebSocket responses stay open for as long as the client listens.
func Serve(ctx context.Context, name, addr string, h http.Handler) error {
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("listening", "server", name, "addr", addr)
		errCh <- srv.ListenAndServe()
	}()

	var runErr error
	select {
	case runErr = <-errCh:
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && runErr == nil {
		runErr = err
	}
	if errors.Is(runErr, http.ErrServerClosed) {
		return nil
	}
	return runErr
}
