package store

import (
	"sync"
	"testing"
	"time"
)

func TestApprovals(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	a, b := newThread(t, s), newThread(t, s)

	push := ApprovalRequest{GrantKey: GrantKey{ActionPush, "Octo/App", "refs/heads/renovate/x"}, Summary: "push to renovate/x in octo/app"}
	label := ApprovalRequest{GrantKey: GrantKey{ActionLabel, "octo/app", ""}, Summary: "labels on a new PR in octo/app"}
	if err := s.RequestApprovals(ctx, a.ID, "req-1", []ApprovalRequest{push, label}); err != nil {
		t.Fatal(err)
	}
	// A resent card is stored once.
	if err := s.RequestApprovals(ctx, a.ID, "req-1", []ApprovalRequest{push, label}); err != nil {
		t.Fatal(err)
	}

	key := GrantKey{ActionPush, "octo/APP", "refs/heads/renovate/x"}
	if _, ok, err := s.UseGrants(ctx, a.ID, []GrantKey{key}); ok || err != nil {
		t.Fatalf("a pending approval was used: %v %v", ok, err)
	}

	got, err := s.DecideApprovals(ctx, a.ID, "req-1", true, "me", 10*time.Minute)
	if err != nil || len(got) != 2 || got[0].Status != ApprovalApproved || got[0].DecidedBy != "me" || got[0].Repo != "octo/app" {
		t.Fatalf("decide = %+v, %v", got, err)
	}
	if again, _ := s.DecideApprovals(ctx, a.ID, "req-1", false, "me", 0); len(again) != 0 {
		t.Errorf("a decided card was decided again: %+v", again)
	}

	// Another thread's grant, another ref or another repo do not match.
	for name, c := range map[string]struct {
		thread int64
		key    GrantKey
	}{
		"other thread": {b.ID, key},
		"other ref":    {a.ID, GrantKey{ActionPush, "octo/app", "refs/heads/renovate/y"}},
		"other repo":   {a.ID, GrantKey{ActionPush, "octo/other", "refs/heads/renovate/x"}},
		"other action": {a.ID, GrantKey{ActionClose, "octo/app", "refs/heads/renovate/x"}},
	} {
		if _, ok, _ := s.UseGrants(ctx, c.thread, []GrantKey{c.key}); ok {
			t.Errorf("%s: matched", name)
		}
	}

	// All or none: a key without a grant leaves the others unused.
	if _, ok, _ := s.UseGrants(ctx, a.ID, []GrantKey{key, {ActionWorkflow, "octo/app", ""}}); ok {
		t.Error("used with a key uncovered")
	}
	used, ok, err := s.UseGrants(ctx, a.ID, []GrantKey{key})
	if !ok || err != nil || len(used) != 1 || used[0].Status != ApprovalUsed || used[0].DecidedBy != "me" {
		t.Fatalf("use = %+v %v %v", used, ok, err)
	}
	if _, ok, _ := s.UseGrants(ctx, a.ID, []GrantKey{key}); ok {
		t.Error("a grant was used twice")
	}

	// A grant with no target covers a key with one, once.
	if _, ok, _ := s.UseGrants(ctx, a.ID, []GrantKey{{ActionLabel, "octo/app", "12"}}); !ok {
		t.Error("an any-target grant did not cover #12")
	}
	if _, ok, _ := s.UseGrants(ctx, a.ID, []GrantKey{{ActionLabel, "octo/app", "12"}}); ok {
		t.Error("the any-target grant was used twice")
	}

	// A rejected card grants nothing; an expired grant matches nothing.
	_ = s.RequestApprovals(ctx, a.ID, "req-2", []ApprovalRequest{push})
	if _, err := s.DecideApprovals(ctx, a.ID, "req-2", false, "me", 0); err != nil {
		t.Fatal(err)
	}
	_ = s.RequestApprovals(ctx, a.ID, "req-3", []ApprovalRequest{push})
	if _, err := s.DecideApprovals(ctx, a.ID, "req-3", true, "me", -time.Second); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.UseGrants(ctx, a.ID, []GrantKey{key}); ok {
		t.Error("a rejected or expired grant matched")
	}
}

func TestGrantsAreUsedOnceUnderConcurrency(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	th := newThread(t, s)
	req := ApprovalRequest{GrantKey: GrantKey{ActionWorkflow, "octo/app", ""}, Summary: "run a workflow"}
	if err := s.RequestApprovals(ctx, th.ID, "req", []ApprovalRequest{req}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DecideApprovals(ctx, th.ID, "req", true, "me", time.Minute); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	for range 10 {
		wg.Go(func() {
			if _, ok, err := s.UseGrants(ctx, th.ID, []GrantKey{req.GrantKey}); ok && err == nil {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if wins != 1 {
		t.Errorf("%d requests used one grant", wins)
	}
}
