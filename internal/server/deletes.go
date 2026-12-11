package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jcwearn/agent-hub/internal/store"
)

// deletedThread is a deleted thread as the sidebar lists it, with when it
// goes for good.
type deletedThread struct {
	store.DeletedThread
	PurgeAt time.Time `json:"purgeAt"`
}

// deleteThread stops the thread's session and hides the thread. It can be
// restored until the hourly GC purges it.
func (s *Server) deleteThread(w http.ResponseWriter, r *http.Request) {
	chat, id, user := s.opts.Chat, s.chatID(r), userFrom(r.Context())
	// A pending resume would start the session again.
	s.cancelResume(r, id)
	if err := chat.Sessions.Stop(r.Context(), id, user); err != nil {
		slog.Error("stop session", "thread", id, "err", err)
		writeError(w, http.StatusInternalServerError, "could not stop the session")
		return
	}
	th, err := chat.Store.DeleteThread(r.Context(), id)
	if errors.Is(err, store.ErrSessionLive) {
		writeError(w, http.StatusConflict, "a session started while deleting; try again")
		return
	}
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	s.auditThread(r, user, id, "thread.delete", th.Title)
	w.WriteHeader(http.StatusNoContent)
}

// restoreThread undoes a delete.
func (s *Server) restoreThread(w http.ResponseWriter, r *http.Request) {
	if s.opts.Chat == nil {
		writeError(w, http.StatusServiceUnavailable, "sessions are not configured on this controller")
		return
	}
	id, ok := threadID(w, r)
	if !ok {
		return
	}
	th, err := s.opts.Chat.Store.RestoreThread(r.Context(), id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	s.auditThread(r, userFrom(r.Context()), id, "thread.restore", th.Title)
	writeJSON(w, http.StatusOK, th)
}

// deletedThreads lists the threads that can still be restored.
func (s *Server) deletedThreads(w http.ResponseWriter, r *http.Request) {
	out := []deletedThread{}
	if s.opts.Chat == nil {
		writeJSON(w, http.StatusOK, map[string]any{"threads": out})
		return
	}
	list, err := s.opts.Chat.Store.DeletedThreads(r.Context())
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	for _, d := range list {
		out = append(out, deletedThread{DeletedThread: d, PurgeAt: d.DeletedAt.Add(s.opts.Chat.PurgeAfter)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"threads": out})
}

func (s *Server) auditThread(r *http.Request, actor string, id int64, kind, title string) {
	payload, _ := json.Marshal(map[string]string{"title": title})
	if _, err := s.opts.Chat.Store.Audit(r.Context(), store.AuditEvent{
		Actor: actor, ThreadID: &id, Kind: kind, Target: fmt.Sprintf("thread:%d", id), Payload: payload,
	}); err != nil {
		slog.Error("audit", "kind", kind, "thread", id, "err", err)
	}
}
