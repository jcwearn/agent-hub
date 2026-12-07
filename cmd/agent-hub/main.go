// Command agent-hub is one binary with two roles: the long-running
// controller, and its schema migration, run as an init container.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"golang.org/x/sync/errgroup"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/jcwearn/agent-hub/internal/server"
	"github.com/jcwearn/agent-hub/internal/sessions"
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
	sessCfg, sessionsOn, err := sessionsFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	st, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer st.Close()

	reg := prometheus.NewRegistry()
	reg.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))

	g, ctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		return server.New(st, authFromEnv(os.Getenv), web.Dist()).Run(ctx, envOr("LISTEN_ADDR", ":8080"))
	})
	g.Go(func() error {
		return server.Serve(ctx, "metrics", envOr("METRICS_ADDR", ":9090"), promhttp.HandlerFor(reg, promhttp.HandlerOpts{}))
	})

	if !sessionsOn {
		slog.Warn("SESSION_IMAGE is not set: no session pods, so threads cannot run agents")
		return g.Wait()
	}
	kube, err := kubeClient()
	if err != nil {
		return err
	}
	mgr := sessions.New(sessCfg, st, kube, reg)
	g.Go(func() error {
		mgr.Run(ctx)
		return nil
	})
	// Session pods' port: no UI authentication, only their own bearer tokens.
	// The relay (WebSocket) and credential proxy mount here.
	sessionMux := http.NewServeMux()
	g.Go(func() error {
		return server.Serve(ctx, "sessions", envOr("SESSION_LISTEN_ADDR", ":8081"),
			sessions.Authenticate(st, mgr.Heartbeat, sessionMux))
	})
	return g.Wait()
}

func kubeClient() (kubernetes.Interface, error) {
	cfg, err := rest.InClusterConfig()
	if err != nil {
		return nil, fmt.Errorf("kubernetes config (sessions need the in-cluster ServiceAccount): %w", err)
	}
	return kubernetes.NewForConfig(cfg)
}

// sessionsFromEnv reads the session pods' configuration. Sessions are on when
// SESSION_IMAGE is set; then everything they need must be valid.
func sessionsFromEnv(getenv func(string) string) (sessions.Config, bool, error) {
	image := strings.TrimSpace(getenv("SESSION_IMAGE"))
	if image == "" {
		return sessions.Config{}, false, nil
	}
	or := func(key, fallback string) string {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
		return fallback
	}
	var errs []error
	duration := func(key, fallback string) time.Duration {
		d, err := time.ParseDuration(or(key, fallback))
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", key, err))
		}
		return d
	}
	ns := or("SESSION_NAMESPACE", "agent-hub")
	cfg := sessions.Config{
		Namespace:      ns,
		Image:          image,
		ServiceAccount: or("SESSION_SERVICE_ACCOUNT", "agent-hub-session"),
		StorageClass:   or("SESSION_STORAGE_CLASS", "truenas-nfs-sandbox"),
		ControllerURL:  or("SESSION_CONTROLLER_URL", "http://agent-hub."+ns+".svc:8081"),
		GitBotName:     strings.TrimSpace(getenv("GIT_BOT_NAME")),
		GitBotEmail:    strings.TrimSpace(getenv("GIT_BOT_EMAIL")),
		Idle:           duration("SESSION_IDLE", "15m"),
		StartTimeout:   duration("SESSION_START_TIMEOUT", "5m"),
		SilenceTimeout: duration("SESSION_SILENCE_TIMEOUT", "2m"),
		Retention:      duration("PVC_RETENTION", "720h"),
		Interval:       duration("SESSION_RECONCILE_INTERVAL", "15s"),
	}
	var err error
	if cfg.WorkspaceSize, err = resource.ParseQuantity(or("SESSION_WORKSPACE_SIZE", "10Gi")); err != nil {
		errs = append(errs, fmt.Errorf("SESSION_WORKSPACE_SIZE: %w", err))
	}
	if cfg.Cap, err = strconv.Atoi(or("SESSION_CAP", "10")); err != nil {
		errs = append(errs, fmt.Errorf("SESSION_CAP: %w", err))
	}
	if len(errs) == 0 {
		errs = append(errs, cfg.Validate())
	}
	if err := errors.Join(errs...); err != nil {
		return sessions.Config{}, false, fmt.Errorf("session configuration: %w", err)
	}
	return cfg, true, nil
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
