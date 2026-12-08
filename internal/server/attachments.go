package server

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jcwearn/agent-hub/internal/store"
)

// uploadTimeout is how long one upload may take to arrive.
const uploadTimeout = 2 * time.Minute

// imageTypes are the images the model reads as images. Any other file is
// written to the workspace for the agent to open.
var imageTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// mediaType is what a file is, from its bytes and never from what the
// browser said: one of imageTypes, text/plain or application/octet-stream.
func mediaType(data []byte) string {
	t, _, _ := mime.ParseMediaType(http.DetectContentType(data))
	switch {
	case imageTypes[t]:
		return t
	case strings.HasPrefix(t, "text/"):
		return "text/plain"
	}
	return "application/octet-stream"
}

// attachmentName keeps a file name's last element, without control
// characters, and at most store.MaxAttachmentName characters.
func attachmentName(name string) string {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || name == "/" {
		name = "file"
	}
	if r := []rune(name); len(r) > store.MaxAttachmentName {
		name = string(r[len(r)-store.MaxAttachmentName:])
	}
	return name
}

// uploadAttachment stores one file, the multipart form's "file" part, for
// the next message to send.
func (s *Server) uploadAttachment(w http.ResponseWriter, r *http.Request) {
	chat, id := s.opts.Chat, s.chatID(r)
	// The server's 30s read timeout is too short for 10 MB from a phone.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(uploadTimeout))
	r.Body = http.MaxBytesReader(w, r.Body, store.MaxAttachmentSize+64<<10)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "send the file as multipart/form-data")
		return
	}
	for {
		part, err := mr.NextPart()
		if err != nil {
			writeError(w, http.StatusBadRequest, `no "file" part`)
			return
		}
		if part.FormName() != "file" {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(part, store.MaxAttachmentSize+1))
		var tooBig *http.MaxBytesError
		switch {
		case errors.As(err, &tooBig) || len(data) > store.MaxAttachmentSize:
			writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("a file can be at most %d MB", store.MaxAttachmentSize>>20))
			return
		case err != nil:
			writeError(w, http.StatusBadRequest, "could not read the file")
			return
		case len(data) == 0:
			writeError(w, http.StatusUnprocessableEntity, "the file is empty")
			return
		}
		a, err := chat.Store.CreateAttachment(r.Context(), id, attachmentName(part.FileName()), mediaType(data), data, userFrom(r.Context()))
		if err != nil {
			writeStoreError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, a)
		return
	}
}

// attachment serves one of the thread's files: an image inline, for its
// thumbnail, anything else as a download.
func (s *Server) attachment(w http.ResponseWriter, r *http.Request) {
	aid, err := strconv.ParseInt(r.PathValue("attachmentId"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "attachment not found")
		return
	}
	a, err := s.opts.Chat.Store.Attachment(r.Context(), s.chatID(r), aid)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "attachment not found")
		return
	}
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	disposition := "attachment"
	if imageTypes[a.MediaType] {
		disposition = "inline"
	}
	h := w.Header()
	h.Set("Content-Type", a.MediaType)
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": a.Name}))
	h.Set("Cache-Control", "private, max-age=86400, immutable")
	_, _ = w.Write(a.Data)
}
