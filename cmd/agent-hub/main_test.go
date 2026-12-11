package main

import (
	"encoding/json"
	"slices"
	"testing"
	"time"
)

func TestAuthFromEnvFailsClosed(t *testing.T) {
	tests := []struct {
		name       string
		env        map[string]string
		wantLocked bool
		wantHeader string
		wantUsers  []string
	}{
		{"nothing set locks", nil, true, "", nil},
		{"header without users locks", map[string]string{"AUTH_HEADER": "X-Auth-Email"}, true, "X-Auth-Email", nil},
		{"users without header locks", map[string]string{"ALLOWED_USERS": "me@example.com"}, true, "", []string{"me@example.com"}},
		{"header and users", map[string]string{"AUTH_HEADER": " X-Auth-Email ", "ALLOWED_USERS": " a@example.com, ,b@example.com "},
			false, "X-Auth-Email", []string{"a@example.com", "b@example.com"}},
		{"explicitly open", map[string]string{"INSECURE_NO_AUTH": "true"}, false, "", nil},
		{"open needs exactly true", map[string]string{"INSECURE_NO_AUTH": "1"}, true, "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := authFromEnv(func(k string) string { return tt.env[k] })
			if opts.Locked != tt.wantLocked || opts.AuthHeader != tt.wantHeader || !slices.Equal(opts.AllowedUsers, tt.wantUsers) {
				t.Errorf("authFromEnv = %+v", opts)
			}
		})
	}
}

func TestRunUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"nope"}, {"controller", "extra"}} {
		if got := run(args); got != 2 {
			t.Errorf("run(%q) = %d, want 2", args, got)
		}
	}
}

func TestSessionsFromEnv(t *testing.T) {
	if _, on, err := sessionsFromEnv(func(string) string { return "" }); on || err != nil {
		t.Errorf("no SESSION_IMAGE: on = %v, err = %v; want off", on, err)
	}

	base := map[string]string{
		"SESSION_IMAGE": "ghcr.io/jcwearn/agent-hub-session:1.0.0",
		"GIT_BOT_NAME":  "agent-hub[bot]",
		"GIT_BOT_EMAIL": "1+agent-hub[bot]@users.noreply.github.com",
	}
	env := func(extra map[string]string) func(string) string {
		return func(k string) string {
			if v, ok := extra[k]; ok {
				return v
			}
			return base[k]
		}
	}

	cfg, on, err := sessionsFromEnv(env(nil))
	if err != nil || !on {
		t.Fatalf("defaults: on = %v, err = %v", on, err)
	}
	if cfg.Cap != 10 || cfg.Idle != 15*time.Minute || cfg.Namespace != "agent-hub" ||
		cfg.ControllerURL != "http://agent-hub.agent-hub.svc:8081" || cfg.WorkspaceSize.String() != "10Gi" ||
		cfg.StorageClass != "truenas-nfs-sandbox" || cfg.Retention != 30*24*time.Hour || cfg.PurgeAfter != 7*24*time.Hour || cfg.StallTimeout != time.Hour || cfg.KubeView {
		t.Errorf("defaults = %+v", cfg)
	}

	for name, extra := range map[string]map[string]string{
		"no bot identity": {"GIT_BOT_NAME": ""},
		"bad cap":         {"SESSION_CAP": "ten"},
		"zero cap":        {"SESSION_CAP": "0"},
		"bad duration":    {"SESSION_IDLE": "soon"},
		"bad size":        {"SESSION_WORKSPACE_SIZE": "big"},
		"bad URL":         {"SESSION_CONTROLLER_URL": "agent-hub:8081"},
		"bad kube view":   {"SESSION_KUBE_VIEW": "yes"},
	} {
		if _, _, err := sessionsFromEnv(env(extra)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestSessionsKubeView(t *testing.T) {
	env := map[string]string{
		"SESSION_IMAGE": "ghcr.io/jcwearn/agent-hub-session:1.0.0",
		"GIT_BOT_NAME":  "agent-hub[bot]",
		"GIT_BOT_EMAIL": "1+agent-hub[bot]@users.noreply.github.com",
	}
	for v, want := range map[string]bool{"": false, "false": false, "true": true, "\ttrue\n": true} {
		env["SESSION_KUBE_VIEW"] = v
		cfg, _, err := sessionsFromEnv(func(k string) string { return env[k] })
		if err != nil || cfg.KubeView != want {
			t.Errorf("SESSION_KUBE_VIEW=%q: KubeView = %v, err = %v", v, cfg.KubeView, err)
		}
	}
}

func TestLimitsFromEnv(t *testing.T) {
	a, g, err := limitsFromEnv(func(string) string { return "" })
	if err != nil || a.PerMinute != 60 || a.Burst != 20 || a.Concurrency != 4 || g.PerMinute != 300 || g.Burst != 60 || g.Concurrency != 0 {
		t.Fatalf("defaults = %+v, %+v, %v", a, g, err)
	}
	var body struct {
		Type  string
		Error struct{ Type, Message string }
	}
	if err := json.Unmarshal(a.ErrorBody("slow down"), &body); err != nil || body.Error.Type != "rate_limit_error" || body.Error.Message != "slow down" {
		t.Errorf("anthropic body = %s", a.ErrorBody("slow down"))
	}
	if got := string(g.ErrorBody("slow down")); got != `{"message":"slow down"}` {
		t.Errorf("github body = %s", got)
	}
	env := map[string]string{"ANTHROPIC_RATE": "120", "ANTHROPIC_CONCURRENCY": "8", "GITHUB_BURST": "10"}
	a, g, err = limitsFromEnv(func(k string) string { return env[k] })
	if err != nil || a.PerMinute != 120 || a.Concurrency != 8 || g.Burst != 10 {
		t.Errorf("set = %+v, %+v, %v", a, g, err)
	}
	for name, env := range map[string]map[string]string{
		"not a number":  {"GITHUB_RATE": "fast"},
		"zero rate":     {"ANTHROPIC_RATE": "0"},
		"zero burst":    {"GITHUB_BURST": "0"},
		"negative conc": {"ANTHROPIC_CONCURRENCY": "-1"},
	} {
		if _, _, err := limitsFromEnv(func(k string) string { return env[k] }); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestProxyFromEnv(t *testing.T) {
	cfg, err := proxyFromEnv(func(string) string { return "" })
	if err != nil || cfg.TokenFile != "/var/run/claude/token" || cfg.Upstream.String() != "https://api.anthropic.com" || !cfg.Issued.IsZero() {
		t.Errorf("defaults = %+v, %v", cfg, err)
	}
	cfg, err = proxyFromEnv(func(k string) string { return map[string]string{"CLAUDE_TOKEN_ISSUED": "2026-12-01"}[k] })
	if err != nil || !cfg.Issued.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("issued date = %v, %v", cfg.Issued, err)
	}
	for name, env := range map[string]map[string]string{
		"plain http upstream": {"ANTHROPIC_UPSTREAM": "http://api.anthropic.com"},
		"bad issued date":     {"CLAUDE_TOKEN_ISSUED": "last week"},
	} {
		if _, err := proxyFromEnv(func(k string) string { return env[k] }); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestGitHubFromEnv(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantOn  bool
		wantErr bool
	}{
		{"nothing set is off", nil, false, false},
		{"all set", map[string]string{"GITHUB_APP_ID": " 123 ", "GITHUB_APP_KEY_FILE": "/k", "GITHUB_OWNER": "octo-cat"}, true, false},
		{"no owner", map[string]string{"GITHUB_APP_ID": "123", "GITHUB_APP_KEY_FILE": "/k"}, false, true},
		{"bad owner", map[string]string{"GITHUB_APP_ID": "123", "GITHUB_APP_KEY_FILE": "/k", "GITHUB_OWNER": "o/../x"}, false, true},
		{"id alone", map[string]string{"GITHUB_APP_ID": "123"}, false, true},
		{"key alone", map[string]string{"GITHUB_APP_KEY_FILE": "/k"}, false, true},
		{"id not a number", map[string]string{"GITHUB_APP_ID": "agent-hub", "GITHUB_APP_KEY_FILE": "/k", "GITHUB_OWNER": "o"}, false, true},
		{"bad refresh", map[string]string{"GITHUB_APP_ID": "1", "GITHUB_APP_KEY_FILE": "/k", "GITHUB_OWNER": "o", "GITHUB_REGISTRY_REFRESH": "soon"}, false, true},
		{"zero refresh", map[string]string{"GITHUB_APP_ID": "1", "GITHUB_APP_KEY_FILE": "/k", "GITHUB_OWNER": "o", "GITHUB_REGISTRY_REFRESH": "0s"}, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, on, err := githubFromEnv(func(k string) string { return tt.env[k] })
			if on != tt.wantOn || (err != nil) != tt.wantErr {
				t.Fatalf("on = %v, err = %v", on, err)
			}
			if on && (cfg.App.AppID != "123" || cfg.App.KeyFile != "/k" || cfg.Refresh != 10*time.Minute || cfg.Owner != "octo-cat") {
				t.Errorf("cfg = %+v", cfg)
			}
		})
	}
}

func TestVaultURLFromEnv(t *testing.T) {
	get := func(v string) func(string) string {
		return func(k string) string {
			if k == "BITWARDEN_VAULT_URL" {
				return v
			}
			return ""
		}
	}
	for in, want := range map[string]string{
		"":                                     "https://vault.bitwarden.com",
		"https://vault.example.com\t":          "https://vault.example.com",
		"https://vault.example.com/#/sm/org-1": "https://vault.example.com/#/sm/org-1",
	} {
		if got, err := vaultURLFromEnv(get(in)); err != nil || got != want {
			t.Errorf("%q = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"http://vault.example.com", "javascript:alert(1)", "https://u:p@vault.example.com",
		"vault.example.com", "/vault", "https://vault.example.com/?next=x", "https:opaque"} {
		if got, err := vaultURLFromEnv(get(bad)); err == nil {
			t.Errorf("%q accepted as %q", bad, got)
		}
	}
}

func TestSecretsRepoFromEnv(t *testing.T) {
	get := func(v string) func(string) string {
		return func(k string) string {
			if k == "SECRETS_REPO" {
				return v
			}
			return ""
		}
	}
	if repo, err := secretsRepoFromEnv(get("")); err != nil || repo != "jcwearn/k3s-cluster" {
		t.Errorf("default = %q, %v", repo, err)
	}
	if repo, err := secretsRepoFromEnv(get(" octo/cluster ")); err != nil || repo != "octo/cluster" {
		t.Errorf("set = %q, %v", repo, err)
	}
	for _, bad := range []string{"cluster", "/cluster", "octo/", "octo/a/b"} {
		if _, err := secretsRepoFromEnv(get(bad)); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}
