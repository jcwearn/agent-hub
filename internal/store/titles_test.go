package store

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestTitleFrom(t *testing.T) {
	long := "Rework the retry loop in the HTTP client so that transient failures back off exponentially"
	for _, tc := range []struct{ in, want string }{
		{"Fix the flaky login test", "Fix the flaky login test"},
		{"@example/app the client gives up early. Add retries.", "The client gives up early"},
		{"@app @infra bump the chart", "Bump the chart"},
		{"/review-diff check my changes please", "Check my changes please"},
		{"/review-diff", ""},
		{"Why does `go test` hang? It did not before.", "Why does go test hang?"},
		{"# Deploy plan\n\nmore text", "Deploy plan"},
		{"- [docs](https://example.com) need a fix", "Docs need a fix"},
		{"```\ncode only\n```\nThen explain it", "Then explain it"},
		{"\n\n   \n  hello   world  ", "Hello world"},
		{"Version 1.2.3 is broken", "Version 1.2.3 is broken"},
		{long, "Rework the retry loop in the HTTP client so that transient…"},
		{"", ""},
	} {
		if got := TitleFrom(tc.in); got != tc.want {
			t.Errorf("TitleFrom(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if got := TitleFrom(strings.Repeat("x", 200)); len([]rune(got)) > MaxAutoTitleLen+1 {
		t.Errorf("unbroken text: %d runes", len([]rune(got)))
	}
}

func TestSetTitleIfDefault(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()

	th, err := s.CreateThread(ctx, "", "me@example.com")
	if err != nil {
		t.Fatal(err)
	}
	ev, err := s.SetTitleIfDefault(ctx, th.ID, "Fix the login test")
	if err != nil {
		t.Fatal(err)
	}
	var payload struct{ Title string }
	if err := json.Unmarshal(ev.Payload, &payload); err != nil || ev.Kind != "thread_title" || payload.Title != "Fix the login test" {
		t.Errorf("event = %s %s (%v)", ev.Kind, ev.Payload, err)
	}
	if got, _ := s.Thread(ctx, th.ID); got.Title != "Fix the login test" {
		t.Errorf("title = %q", got.Title)
	}

	// Titled once: a later message leaves it.
	if _, err := s.SetTitleIfDefault(ctx, th.ID, "Something else"); !errors.Is(err, ErrNotFound) {
		t.Errorf("second title: err = %v, want ErrNotFound", err)
	}

	// A name the user gave is never replaced.
	named, err := s.CreateThread(ctx, "", "me@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RenameThread(ctx, named.ID, "Mine"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetTitleIfDefault(ctx, named.ID, "Auto"); !errors.Is(err, ErrNotFound) {
		t.Errorf("renamed thread: err = %v, want ErrNotFound", err)
	}
	if got, _ := s.Thread(ctx, named.ID); got.Title != "Mine" {
		t.Errorf("renamed title = %q", got.Title)
	}
	if _, err := s.SetTitleIfDefault(ctx, named.ID, " "); !errors.Is(err, ErrInvalidTitle) {
		t.Errorf("blank: err = %v, want ErrInvalidTitle", err)
	}
}

func TestSetTitleIf(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()

	th, err := s.CreateThread(ctx, "First sentence", "me@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetTitleIf(ctx, th.ID, "First sentence", "Summary title"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Thread(ctx, th.ID); got.Title != "Summary title" {
		t.Errorf("title = %q", got.Title)
	}
	// The title has moved on: the stale one is not replaced.
	if _, err := s.SetTitleIf(ctx, th.ID, "First sentence", "Late title"); !errors.Is(err, ErrNotFound) {
		t.Errorf("stale: err = %v, want ErrNotFound", err)
	}
}

func TestCleanTitle(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"Fix flaky login test", "Fix flaky login test"},
		{`"Fix flaky login test."`, "Fix flaky login test"},
		{"Title: **Session toolchain**\nExtra line", "Session toolchain"},
		{"  # retry backoff  ", "Retry backoff"},
		{"\n\n", ""},
	} {
		if got := CleanTitle(tc.in); got != tc.want {
			t.Errorf("CleanTitle(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
