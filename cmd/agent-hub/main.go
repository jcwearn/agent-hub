// Command agent-hub is one binary with two roles: the long-running
// controller, and its schema migration, run as an init container.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"regexp"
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

	"github.com/jcwearn/agent-hub/internal/broker"
	"github.com/jcwearn/agent-hub/internal/credproxy"
	"github.com/jcwearn/agent-hub/internal/ghproxy"
	"github.com/jcwearn/agent-hub/internal/github"
	"github.com/jcwearn/agent-hub/internal/ratelimit"
	"github.com/jcwearn/agent-hub/internal/relay"
	"github.com/jcwearn/agent-hub/internal/resume"
	"github.com/jcwearn/agent-hub/internal/secrets"
	"github.com/jcwearn/agent-hub/internal/secretwatch"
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
		return server.Serve(ctx, "metrics", envOr("METRICS_ADDR", ":9090"), promhttp.HandlerFor(reg, promhttp.HandlerOpts{}))
	})

	ghCfg, ghOn, err := githubFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	var gh *github.Client
	if ghOn {
		app, err := github.New(ghCfg.App)
		if err != nil {
			return err
		}
		gh = &github.Client{App: app, Tokens: github.NewTokens(app, reg), Registry: github.NewRegistry(app, reg)}
		g.Go(func() error {
			gh.Registry.Run(ctx, ghCfg.Refresh)
			return nil
		})
		sessCfg.GitHubOwner = ghCfg.Owner
		slog.Info("GitHub App on", "app", ghCfg.App.AppID, "owner", ghCfg.Owner)
	} else {
		slog.Warn("GITHUB_APP_ID and GITHUB_APP_KEY_FILE are not set: agents have no GitHub access")
	}

	opts := authFromEnv(os.Getenv)
	if opts.VaultURL, err = vaultURLFromEnv(os.Getenv); err != nil {
		return err
	}
	if sessionsOn {
		chat, sessionHandler, err := startSessions(ctx, g, sessCfg, st, reg, gh)
		if err != nil {
			return err
		}
		opts.Chat = chat
		g.Go(func() error {
			return server.Serve(ctx, "sessions", envOr("SESSION_LISTEN_ADDR", ":8081"), sessionHandler)
		})
	} else {
		slog.Warn("SESSION_IMAGE is not set: no session pods, so threads cannot run agents")
	}
	g.Go(func() error {
		return server.New(st, opts, web.Dist()).Run(ctx, envOr("LISTEN_ADDR", ":8080"))
	})
	return g.Wait()
}

// startSessions starts the session manager, and returns the chat API's
// dependencies and the handler for session pods' port. That port has no UI
// authentication: each request carries its session's bearer token. It
// serves the relay's WebSocket, the credential proxy and, when the GitHub
// App is configured (gh is not nil), the github-proxy.
func startSessions(ctx context.Context, g *errgroup.Group, cfg sessions.Config, st *store.Store, reg *prometheus.Registry, gh *github.Client) (*server.Chat, http.Handler, error) {
	proxyCfg, err := proxyFromEnv(os.Getenv)
	if err != nil {
		return nil, nil, err
	}
	proxy, err := credproxy.New(proxyCfg, reg)
	if err != nil {
		return nil, nil, err
	}
	anthropicLimit, githubLimit, err := limitsFromEnv(os.Getenv)
	if err != nil {
		return nil, nil, err
	}
	limited := ratelimit.NewMetric(reg)
	kube, err := kubeClient()
	if err != nil {
		return nil, nil, err
	}
	b := broker.New()
	mgr := sessions.New(cfg, st, kube, reg)
	mgr.OnEvent = b.PublishEvent
	rel := relay.New(st, b, mgr.Heartbeat)
	g.Go(func() error {
		mgr.Run(ctx)
		return nil
	})
	res := &resume.Resumer{Store: st, Sessions: mgr, Agents: rel, Publish: b.PublishEvent, LimitedUntil: proxy.LimitedUntil}
	rel.OnTurnEnd = res.TurnEnded
	g.Go(func() error {
		res.Run(ctx)
		return nil
	})

	mux := http.NewServeMux()
	mux.Handle("/anthropic/", ratelimit.New(anthropicLimit, st, limited).Wrap(http.StripPrefix("/anthropic", proxy)))
	mux.Handle("GET /session/ws", rel)
	mux.Handle("GET /session/attachments/{id}", relay.Attachment(st))
	if gh != nil {
		gp := ghproxy.New(ghproxy.Config{
			API: &url.URL{Scheme: "https", Host: "api.github.com"},
			Git: &url.URL{Scheme: "https", Host: "github.com"},
			Bot: cfg.GitBotName,
		}, gh, st, reg)
		mux.Handle("/github/", ratelimit.New(githubLimit, st, limited).Wrap(http.StripPrefix("/github", gp)))
		mux.Handle("POST /session/repos", relay.AddRepo(st, gh.Registry))
		slog.Info("github-proxy on", "bot", cfg.GitBotName)
	}
	chat := &server.Chat{Store: st, Sessions: mgr, Agents: rel, Broker: b, Titles: proxy, Resume: res, Plan: proxy.PlanUsage, PurgeAfter: cfg.PurgeAfter}
	if gh != nil {
		chat.Repos, chat.PRs = gh.Registry, gh
		repo, err := secretsRepoFromEnv(os.Getenv)
		if err != nil {
			return nil, nil, err
		}
		checker := &secrets.Checker{Source: gh, Owners: st, Repo: repo}
		mux.Handle("POST /session/secrets", relay.RequestSecret(st, checker, b.PublishEvent))
		chat.Secrets = checker
		watch := &secretwatch.Watcher{Store: st, GitHub: gh, Sessions: mgr, Agents: rel, Publish: b.PublishEvent}
		g.Go(func() error {
			watch.Run(ctx)
			return nil
		})
		slog.Info("secret cards on", "repo", repo)
	}
	return chat, sessions.Authenticate(st, mgr.Heartbeat, mux), nil
}

// secretsRepoFromEnv reads the repo whose ExternalSecrets secret cards are
// for.
func secretsRepoFromEnv(getenv func(string) string) (string, error) {
	repo := envOrFrom(getenv, "SECRETS_REPO", "jcwearn/k3s-cluster")
	if owner, name, ok := strings.Cut(repo, "/"); !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return "", fmt.Errorf("SECRETS_REPO must be owner/name, not %q", repo)
	}
	return repo, nil
}

// vaultURLFromEnv reads the Bitwarden web vault secret cards link to. It
// must be an https URL; a path and a fragment are allowed, since the web
// vault routes by fragment.
func vaultURLFromEnv(getenv func(string) string) (string, error) {
	v := envOrFrom(getenv, "BITWARDEN_VAULT_URL", "https://vault.bitwarden.com")
	u, err := url.Parse(v)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Opaque != "" {
		return "", fmt.Errorf("BITWARDEN_VAULT_URL must be an https URL with no user or query, not %q", v)
	}
	return v, nil
}

// limitsFromEnv reads each session's limits on the two proxies. Rates are
// requests per minute.
func limitsFromEnv(getenv func(string) string) (anthropic, gh ratelimit.Config, err error) {
	num := func(key string, fallback float64) float64 {
		v := strings.TrimSpace(getenv(key))
		if v == "" {
			return fallback
		}
		f, perr := strconv.ParseFloat(v, 64)
		if perr != nil {
			err = errors.Join(err, fmt.Errorf("%s %q is not a number", key, v))
		}
		return f
	}
	anthropic = ratelimit.Config{
		Name:        "anthropic",
		PerMinute:   num("ANTHROPIC_RATE", 60),
		Burst:       int(num("ANTHROPIC_BURST", 20)),
		Concurrency: int(num("ANTHROPIC_CONCURRENCY", 4)),
		ErrorBody: func(m string) []byte {
			b, _ := json.Marshal(map[string]any{"type": "error", "error": map[string]string{"type": "rate_limit_error", "message": m}})
			return b
		},
	}
	gh = ratelimit.Config{
		Name:      "github",
		PerMinute: num("GITHUB_RATE", 300),
		Burst:     int(num("GITHUB_BURST", 60)),
		ErrorBody: func(m string) []byte {
			b, _ := json.Marshal(map[string]string{"message": m})
			return b
		},
	}
	if err != nil {
		return anthropic, gh, err
	}
	return anthropic, gh, errors.Join(anthropic.Validate(), gh.Validate())
}

// proxyFromEnv reads the credential proxy's configuration. CLAUDE_TOKEN_ISSUED
// is the token's issue date (2006-01-02 or RFC 3339), for the token-age metric.
func proxyFromEnv(getenv func(string) string) (credproxy.Config, error) {
	cfg := credproxy.Config{TokenFile: envOrFrom(getenv, "CLAUDE_TOKEN_FILE", "/var/run/claude/token")}
	u, err := url.Parse(envOrFrom(getenv, "ANTHROPIC_UPSTREAM", "https://api.anthropic.com"))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return cfg, fmt.Errorf("ANTHROPIC_UPSTREAM must be an https URL")
	}
	cfg.Upstream = u
	if v := strings.TrimSpace(getenv("CLAUDE_TOKEN_ISSUED")); v != "" {
		t, err := time.Parse(time.DateOnly, v)
		if err != nil {
			if t, err = time.Parse(time.RFC3339, v); err != nil {
				return cfg, fmt.Errorf("CLAUDE_TOKEN_ISSUED %q is not a date (2006-01-02) or an RFC 3339 time", v)
			}
		}
		cfg.Issued = t
	}
	return cfg, nil
}

// githubConfig is the GitHub App and how often its registry is refreshed.
type githubConfig struct {
	App     github.Config
	Refresh time.Duration
	// Owner is the account the App is installed on. Session pods send git for
	// its repos through the github-proxy; other repos they reach directly,
	// without credentials.
	Owner string
}

var githubLogin = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)

// githubFromEnv reads the GitHub App's configuration. It is on when both the
// App ID and its key file are set; one without the other is a mistake.
func githubFromEnv(getenv func(string) string) (githubConfig, bool, error) {
	id := strings.TrimSpace(getenv("GITHUB_APP_ID"))
	keyFile := strings.TrimSpace(getenv("GITHUB_APP_KEY_FILE"))
	if id == "" && keyFile == "" {
		return githubConfig{}, false, nil
	}
	if id == "" || keyFile == "" {
		return githubConfig{}, false, errors.New("GITHUB_APP_ID and GITHUB_APP_KEY_FILE must be set together")
	}
	owner := strings.TrimSpace(getenv("GITHUB_OWNER"))
	if !githubLogin.MatchString(owner) {
		return githubConfig{}, false, fmt.Errorf("GITHUB_OWNER must be the GitHub account the App is installed on, not %q", owner)
	}
	if _, err := strconv.ParseInt(id, 10, 64); err != nil {
		return githubConfig{}, false, fmt.Errorf("GITHUB_APP_ID %q is not a number", id)
	}
	refresh, err := time.ParseDuration(envOrFrom(getenv, "GITHUB_REGISTRY_REFRESH", "10m"))
	if err != nil || refresh <= 0 {
		return githubConfig{}, false, fmt.Errorf("GITHUB_REGISTRY_REFRESH must be a positive duration")
	}
	return githubConfig{App: github.Config{AppID: id, KeyFile: keyFile}, Refresh: refresh, Owner: owner}, true, nil
}

func envOrFrom(getenv func(string) string, key, fallback string) string {
	if v := strings.TrimSpace(getenv(key)); v != "" {
		return v
	}
	return fallback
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
	or := func(key, fallback string) string { return envOrFrom(getenv, key, fallback) }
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
		StallTimeout:   duration("SESSION_STALL_TIMEOUT", "1h"),
		Retention:      duration("PVC_RETENTION", "720h"),
		PurgeAfter:     duration("THREAD_PURGE_AFTER", "168h"),
		Interval:       duration("SESSION_RECONCILE_INTERVAL", "15s"),
	}
	switch v := strings.TrimSpace(getenv("SESSION_KUBE_VIEW")); v {
	case "", "false":
	case "true":
		cfg.KubeView = true
	default:
		errs = append(errs, fmt.Errorf("SESSION_KUBE_VIEW must be true or false, not %q", v))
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
