// Command agent-hub is one binary with two roles: the long-running
// controller, and its schema migration, run as an init container.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/jcwearn/agent-hub/internal/server"
	"github.com/jcwearn/agent-hub/internal/store"
	"github.com/jcwearn/agent-hub/web"
)

const usage = "usage: agent-hub <controller|migrate>"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var err error
	switch args[0] {
	case "controller":
		err = runController(ctx)
	case "migrate":
		err = runMigrate(ctx)
	default:
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}

	if err != nil {
		slog.Error("exiting", "err", err)
		return 1
	}
	return 0
}

func runController(ctx context.Context) error {
	st, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer st.Close()

	return server.New(st, authFromEnv(os.Getenv), web.Dist()).Run(ctx, envOr("LISTEN_ADDR", ":8080"))
}

// authFromEnv reads the UI's authentication settings. It fails closed: with
// neither an allowlist nor an explicit INSECURE_NO_AUTH=true, the UI locks.
func authFromEnv(getenv func(string) string) server.Options {
	var opts server.Options
	opts.AuthHeader = strings.TrimSpace(getenv("AUTH_HEADER"))
	for _, v := range strings.Split(getenv("ALLOWED_USERS"), ",") {
		if v = strings.TrimSpace(v); v != "" {
			opts.AllowedUsers = append(opts.AllowedUsers, v)
		}
	}
	switch {
	case opts.AuthHeader != "" && len(opts.AllowedUsers) > 0:
		slog.Info("authentication on", "header", opts.AuthHeader, "users", len(opts.AllowedUsers))
	case opts.AuthHeader != "":
		opts.Locked = true
		slog.Error("locked: AUTH_HEADER is set but ALLOWED_USERS is empty, so nobody could use it")
	case getenv("INSECURE_NO_AUTH") == "true":
		slog.Warn("INSECURE_NO_AUTH=true: anyone who can reach the controller can use it")
	default:
		opts.Locked = true
		slog.Error("locked: set AUTH_HEADER and ALLOWED_USERS (the header your authenticating proxy sets), " +
			"or INSECURE_NO_AUTH=true for local development")
	}
	return opts
}

func runMigrate(ctx context.Context) error {
	st, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		return err
	}
	slog.Info("migrations applied")
	return nil
}

// openStore connects with the DB_* variables, which CNPG's app Secret
// supplies in the cluster.
func openStore(ctx context.Context) (*store.Store, error) {
	host, name, user, pass := os.Getenv("DB_HOST"), os.Getenv("DB_NAME"), os.Getenv("DB_USER"), os.Getenv("DB_PASSWORD")
	if host == "" || name == "" || user == "" {
		return nil, errors.New("DB_HOST, DB_NAME and DB_USER must be set")
	}
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(user, pass),
		Host:     host,
		Path:     "/" + name,
		RawQuery: "sslmode=" + envOr("DB_SSLMODE", "require"),
	}
	return store.Open(ctx, u.String())
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
