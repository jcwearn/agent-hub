package sessions

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/jcwearn/agent-hub/internal/store"
)

// newToken returns a random bearer token and the sha256 the store keeps.
func newToken() (token string, hash []byte, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	token = hex.EncodeToString(b)
	return token, HashToken(token), nil
}

// HashToken is how session tokens are stored and looked up.
func HashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// TokenLookup finds the live session a token hash belongs to.
type TokenLookup interface {
	SessionByTokenHash(ctx context.Context, hash []byte) (store.Session, error)
}

type sessionKey struct{}

// SessionFrom returns the session Authenticate admitted the request for.
func SessionFrom(ctx context.Context) (store.Session, bool) {
	s, ok := ctx.Value(sessionKey{}).(store.Session)
	return s, ok
}

// Authenticate admits requests that carry a live session's bearer token, and
// records the session in the request's context. A token stops working the
// moment its session ends. Every admitted request also counts as a sign of
// life (see Manager.Heartbeat).
func Authenticate(st TokenLookup, heartbeat func(sessionID int64), next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || token == "" {
			http.Error(w, "missing bearer token", http.StatusUnauthorized)
			return
		}
		sess, err := st.SessionByTokenHash(r.Context(), HashToken(token))
		if errors.Is(err, store.ErrNotFound) {
			slog.Warn("session request refused: unknown or revoked token", "method", r.Method, "path", r.URL.Path)
			http.Error(w, "unknown or revoked token", http.StatusUnauthorized)
			return
		}
		if err != nil {
			slog.Error("session token lookup", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		heartbeat(sess.ID)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionKey{}, sess)))
	})
}
