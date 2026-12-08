package server

import (
	"errors"
	"log/slog"
	"net/http"
	"regexp"

	"github.com/jcwearn/agent-hub/internal/relay"
)

// repoDir is a repo's directory under the workspace: its name.
var repoDir = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)

// maxFilesPath bounds a path asked about.
const maxFilesPath = 4096

// files answers from the live session's workspace: a directory listing, a
// file's content, or a repo's uncommitted changes. agent-host checks that
// the path stays in the workspace. Without a live session it answers 409.
func (s *Server) files(op string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		path, repo := r.URL.Query().Get("path"), r.PathValue("repo")
		if len(path) > maxFilesPath {
			writeError(w, http.StatusBadRequest, "the path is too long")
			return
		}
		if op == relay.FilesDiff && (!repoDir.MatchString(repo) || repo == "." || repo == "..") {
			writeError(w, http.StatusBadRequest, "name a repo by its directory in the workspace")
			return
		}
		if op == relay.FilesRead && path == "" {
			writeError(w, http.StatusBadRequest, "name a file with ?path=")
			return
		}
		result, err := s.opts.Chat.Agents.Files(r.Context(), s.chatID(r), op, path, repo)
		var refused *relay.FilesError
		switch {
		case errors.Is(err, relay.ErrNotConnected):
			writeError(w, http.StatusConflict, "the session is not running: start the session to see its files")
		case errors.As(err, &refused):
			writeError(w, http.StatusUnprocessableEntity, refused.Message)
		case errors.Is(err, relay.ErrFilesTimeout):
			writeError(w, http.StatusGatewayTimeout, err.Error())
		case err != nil:
			slog.Warn("files", "thread", s.chatID(r), "op", op, "err", err)
			writeError(w, http.StatusBadGateway, "could not reach the session")
		default:
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(result)
		}
	}
}
