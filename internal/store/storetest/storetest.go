// Package storetest gives other packages' tests a real, migrated store: a
// throwaway Postgres for the package, and a fresh schema for each test.
package storetest

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres/v2"
	"github.com/jackc/pgx/v5"

	"github.com/jcwearn/agent-hub/internal/store"
)

var (
	databaseURL string
	schemas     atomic.Int64
)

// Main runs a package's tests against Postgres 16 (the major the cluster's
// CNPG image runs), started for the run unless AGENT_HUB_TEST_DATABASE_URL
// names one. Call it from TestMain: os.Exit(storetest.Main(m)).
func Main(m *testing.M) int {
	if url := os.Getenv("AGENT_HUB_TEST_DATABASE_URL"); url != "" {
		databaseURL = url
		return m.Run()
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, "free port:", err)
		return 1
	}
	port := uint32(l.Addr().(*net.TCPAddr).Port)
	_ = l.Close()
	dir, err := os.MkdirTemp("", "agent-hub-pg-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = os.RemoveAll(dir) }()

	pg := embeddedpostgres.NewDatabase(embeddedpostgres.DefaultConfig().
		Version(embeddedpostgres.V16).
		Port(port).
		RuntimePath(dir + "/runtime").
		DataPath(dir + "/data").
		StartTimeout(60 * time.Second).
		Logger(io.Discard))
	if err := pg.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "start embedded postgres:", err)
		return 1
	}
	defer func() { _ = pg.Stop() }()
	databaseURL = fmt.Sprintf("postgres://postgres:postgres@localhost:%d/postgres?sslmode=disable", port)
	return m.Run()
}

// Open returns a migrated store in a schema of its own, dropped when the test
// ends.
func Open(t testing.TB) *store.Store {
	t.Helper()
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("test_%d_%d", os.Getpid(), schemas.Add(1))
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+quoted+" CASCADE")
		_ = admin.Close(context.Background())
	})
	s, err := store.Open(ctx, databaseURL+"&search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return s
}
