package relay

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
)

// Files operations agent-host answers.
const (
	FilesList = "fs_list"
	FilesRead = "fs_read"
	FilesDiff = "git_diff"
)

// ErrFilesTimeout is returned when agent-host does not answer in time.
var ErrFilesTimeout = errors.New("the session did not answer in time")

// FilesError is agent-host's reason for not answering a files request, such
// as a path outside the workspace or one that does not exist.
type FilesError struct{ Message string }

func (e *FilesError) Error() string { return e.Message }

// Files asks the thread's agent-host about its workspace: op is FilesList
// or FilesRead with a path relative to the workspace, or FilesDiff with a
// repo's directory. It returns agent-host's result, a *FilesError, or
// ErrNotConnected when the thread has no live session.
func (r *Relay) Files(ctx context.Context, threadID int64, op, path, repo string) (json.RawMessage, error) {
	c, err := r.conn(threadID)
	if err != nil {
		return nil, err
	}
	id := rand.Text()
	ch := make(chan up, 1)
	c.mu.Lock()
	c.calls[id] = ch
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.calls, id)
		c.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(ctx, r.FilesTimeout)
	defer cancel()
	if err := c.write(ctx, filesFrame{Type: "files", ID: id, Op: op, Path: path, Repo: repo}); err != nil {
		return nil, fmt.Errorf("send a files request: %w", err)
	}
	select {
	case f := <-ch:
		if f.Error != "" {
			return nil, &FilesError{Message: f.Error}
		}
		return f.Result, nil
	case <-c.done:
		return nil, ErrNotConnected
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, ErrFilesTimeout
		}
		return nil, ctx.Err()
	}
}
