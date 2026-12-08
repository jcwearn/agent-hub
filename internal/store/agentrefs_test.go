package store

import (
	"errors"
	"testing"
)

func TestAgentRefs(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	a, b := newThread(t, s), newThread(t, s)

	if _, ok, err := s.AgentRefOwner(ctx, "octo/app", "refs/heads/agent/x"); ok || err != nil {
		t.Fatalf("unknown ref: ok = %v, err = %v", ok, err)
	}
	if err := s.RecordAgentRef(ctx, "Octo/App", "refs/heads/agent/x", a.ID); err != nil {
		t.Fatal(err)
	}
	if owner, ok, err := s.AgentRefOwner(ctx, "octo/APP", "refs/heads/agent/x"); !ok || err != nil || owner != a.ID {
		t.Errorf("owner = %d, %v, %v; want thread %d (repo case ignored)", owner, ok, err, a.ID)
	}
	if _, ok, _ := s.AgentRefOwner(ctx, "octo/app", "refs/heads/agent/X"); ok {
		t.Error("ref names matched case-insensitively")
	}
	if _, ok, _ := s.AgentRefOwner(ctx, "octo/other", "refs/heads/agent/x"); ok {
		t.Error("a ref in one repo counted in another")
	}

	// Recording again (a recreated branch) moves it.
	if err := s.RecordAgentRef(ctx, "octo/app", "refs/heads/agent/x", b.ID); err != nil {
		t.Fatal(err)
	}
	if owner, _, _ := s.AgentRefOwner(ctx, "octo/app", "refs/heads/agent/x"); owner != b.ID {
		t.Errorf("owner = %d, want %d", owner, b.ID)
	}

	if err := s.RecordAgentRef(ctx, "octo/app", "refs/heads/main", a.ID); err == nil {
		t.Error("recorded a branch outside agent/")
	}
	if err := s.RecordAgentRef(ctx, "octo/app", "refs/heads/agent/y", 999999); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown thread: err = %v, want ErrNotFound", err)
	}

	if err := s.RecordAgentRef(ctx, "octo/infra", "refs/heads/agent/z", b.ID); err != nil {
		t.Fatal(err)
	}
	refs, err := s.ThreadAgentRefs(ctx, b.ID)
	if err != nil || len(refs) != 2 || refs[0] != (AgentRef{Repo: "octo/app", Ref: "refs/heads/agent/x"}) || refs[1].Repo != "octo/infra" {
		t.Errorf("thread refs = %+v, %v", refs, err)
	}
	if refs, _ := s.ThreadAgentRefs(ctx, a.ID); len(refs) != 0 {
		t.Errorf("a's refs (all moved) = %+v", refs)
	}
}

func TestAuditForThread(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	a, b := newThread(t, s), newThread(t, s)
	for _, th := range []int64{a.ID, b.ID, a.ID} {
		if _, err := s.Audit(ctx, AuditEvent{Actor: "x", ThreadID: &th, Kind: "k", Decision: "allow"}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.AuditForThread(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID >= got[1].ID || *got[0].ThreadID != a.ID || got[1].Decision != "allow" {
		t.Errorf("AuditForThread = %+v", got)
	}
}
