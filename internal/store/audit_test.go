package store

import (
	"encoding/json"
	"testing"
)

func TestAuditIsAppendOnly(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	th := newThread(t, s)

	e, err := s.Audit(ctx, AuditEvent{Actor: "controller", ThreadID: &th.ID, Kind: "session.create", Target: "pod/session-1"})
	if err != nil {
		t.Fatal(err)
	}
	if e.ID == 0 || e.At.IsZero() || string(e.Payload) != `{}` {
		t.Errorf("recorded = %+v", e)
	}
	if _, err := s.Audit(ctx, AuditEvent{Actor: "controller", Kind: "pvc.delete", Payload: json.RawMessage(`{"pvc":"thread-1"}`)}); err != nil {
		t.Errorf("audit without a thread: %v", err)
	}
	if _, err := s.Audit(ctx, AuditEvent{Kind: "x"}); err == nil {
		t.Error("audit without an actor was accepted")
	}

	for _, stmt := range []string{
		`UPDATE audit_events SET decision = 'approved'`,
		`DELETE FROM audit_events`,
		`TRUNCATE audit_events`,
	} {
		if _, err := s.pool.Exec(ctx, stmt); err == nil {
			t.Errorf("%s succeeded", stmt)
		}
	}
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events`).Scan(&n); err != nil || n != 2 {
		t.Errorf("rows after tampering = %d, %v; want 2", n, err)
	}
}
