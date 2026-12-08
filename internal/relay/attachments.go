package relay

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/jcwearn/agent-hub/internal/sessions"
	"github.com/jcwearn/agent-hub/internal/store"
)

// AttachmentStore reads a thread's attachments.
type AttachmentStore interface {
	Attachment(ctx context.Context, threadID, id int64) (store.Attachment, error)
}

// Attachment answers agent-host's GET /session/attachments/{id} with the
// file's bytes, for its own thread's attachments only: any other id is 404.
// It must sit behind sessions.Authenticate.
func Attachment(st AttachmentStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess, ok := sessions.SessionFrom(r.Context())
		if !ok {
			http.Error(w, "no session", http.StatusUnauthorized)
			return
		}
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			http.Error(w, "attachment not found", http.StatusNotFound)
			return
		}
		a, err := st.Attachment(r.Context(), sess.ThreadID, id)
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "attachment not found", http.StatusNotFound)
			return
		}
		if err != nil {
			slog.Error("relay: read an attachment", "thread", sess.ThreadID, "attachment", id, "err", err)
			http.Error(w, "agent-hub could not read the attachment", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(a.Data)
	}
}
