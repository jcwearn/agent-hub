package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
)

func TestAttachments(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	a, b := newThread(t, s), newThread(t, s)

	img, err := s.CreateAttachment(ctx, a.ID, "shot.png", "image/png", []byte("png bytes"), "me")
	if err != nil || img.ID == 0 || img.Size != 9 {
		t.Fatalf("create = %+v, %v", img, err)
	}
	doc, _ := s.CreateAttachment(ctx, a.ID, "notes.txt", "text/plain", []byte("hi"), "me")
	other, _ := s.CreateAttachment(ctx, b.ID, "x.txt", "text/plain", []byte("x"), "me")
	if _, err := s.CreateAttachment(ctx, 999999, "x", "text/plain", []byte("x"), "me"); !errors.Is(err, ErrNotFound) {
		t.Errorf("no thread: %v", err)
	}

	// Read back with data, and only by its own thread.
	got, err := s.Attachment(ctx, a.ID, img.ID)
	if err != nil || !bytes.Equal(got.Data, []byte("png bytes")) || got.MediaType != "image/png" {
		t.Fatalf("read = %+v, %v", got, err)
	}
	if _, err := s.Attachment(ctx, b.ID, img.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("another thread's attachment: %v", err)
	}

	// Another thread's upload, a repeat or too many: nothing is claimed.
	for name, ids := range map[string][]int64{
		"other thread": {img.ID, other.ID},
		"repeated":     {img.ID, img.ID},
		"too many":     {1, 2, 3, 4, 5, 6},
	} {
		if _, _, err := s.CreateMessage(ctx, a.ID, "4c9a1d3e-7f5b-4a8c-9d2e-1f3a4b5c6d7e", "", "me", ids); !errors.Is(err, ErrInvalidAttachments) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// A message of attachments alone.
	msg, ev, err := s.CreateMessage(ctx, a.ID, "4c9a1d3e-7f5b-4a8c-9d2e-1f3a4b5c6d7e", "", "me", []int64{img.ID, doc.ID})
	if err != nil || len(msg.Attachments) != 2 || msg.Attachments[0].Name != "shot.png" {
		t.Fatalf("message = %+v, %v", msg, err)
	}
	var payload Message
	if err := json.Unmarshal(ev.Payload, &payload); err != nil || len(payload.Attachments) != 2 || payload.Attachments[1].Name != "notes.txt" {
		t.Errorf("event payload = %s", ev.Payload)
	}
	if bytes.Contains(ev.Payload, []byte("png bytes")) {
		t.Error("the event carries the file's data")
	}
	// A retry returns them; a second message cannot claim them again.
	again, ev2, err := s.CreateMessage(ctx, a.ID, "4c9a1d3e-7f5b-4a8c-9d2e-1f3a4b5c6d7e", "", "me", []int64{img.ID, doc.ID})
	if err != nil || ev2 != nil || len(again.Attachments) != 2 {
		t.Errorf("retry = %+v, %v, %v", again, ev2, err)
	}
	if _, _, err := s.CreateMessage(ctx, a.ID, "5d0b2e4f-8a6c-4b9d-0e3f-2a4b5c6d7e8f", "again", "me", []int64{img.ID}); !errors.Is(err, ErrInvalidAttachments) {
		t.Errorf("claimed twice: %v", err)
	}
	// Blank with none is still refused.
	if _, _, err := s.CreateMessage(ctx, a.ID, "6e1c3f5a-9b7d-4c0e-1f4a-3b5c6d7e8f9a", "  ", "me", nil); !errors.Is(err, ErrInvalidMessage) {
		t.Errorf("blank: %v", err)
	}

	queued, err := s.QueuedMessages(ctx, a.ID)
	if err != nil || len(queued) != 1 || len(queued[0].Attachments) != 2 {
		t.Errorf("queued = %+v, %v", queued, err)
	}
}
