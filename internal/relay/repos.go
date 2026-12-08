package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/jcwearn/agent-hub/internal/github"
	"github.com/jcwearn/agent-hub/internal/sessions"
)

// RepoResolver finds a repo agents may work in, by owner/name or, when only
// one has it, by name.
type RepoResolver interface {
	Resolve(name string) (github.Repo, bool)
}

// RepoStore records a thread's repos.
type RepoStore interface {
	AddThreadRepos(ctx context.Context, threadID int64, repos []string, by string) ([]string, error)
}

// AddRepo answers agent-host's checkout_repo tool: POST /session/repos with
// {"name": "owner/name" or "name"}. A repo the GitHub App is installed on is
// recorded as the thread's, so it is checked out again after a restart, and
// its full name returned; agent-host checks it out. It must sit behind
// sessions.Authenticate.
func AddRepo(st RepoStore, reg RepoResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess, ok := sessions.SessionFrom(r.Context())
		if !ok {
			http.Error(w, "no session", http.StatusUnauthorized)
			return
		}
		var body struct {
			Name string `json:"name"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil || body.Name == "" {
			writeRepoJSON(w, http.StatusBadRequest, map[string]string{"error": `the body must be {"name": "owner/name"}`})
			return
		}
		repo, ok := reg.Resolve(body.Name)
		if !ok {
			writeRepoJSON(w, http.StatusNotFound, map[string]string{"error": fmt.Sprintf(
				"%s is not a repo agent-hub can work in, or more than one repo has that name: give owner/name "+
					"of a repo the agent-hub GitHub App is installed on, or ask the user to install it on this one.", body.Name)})
			return
		}
		if _, err := st.AddThreadRepos(r.Context(), sess.ThreadID, []string{repo.FullName}, fmt.Sprintf("session:%d", sess.ID)); err != nil {
			slog.Error("relay: record a repo", "thread", sess.ThreadID, "repo", repo.FullName, "err", err)
			writeRepoJSON(w, http.StatusInternalServerError, map[string]string{"error": "agent-hub could not record the repo"})
			return
		}
		writeRepoJSON(w, http.StatusOK, map[string]string{"repo": repo.FullName, "defaultBranch": repo.DefaultBranch})
	}
}

func writeRepoJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
