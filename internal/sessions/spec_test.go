package sessions

import (
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
)

func TestPodSpec(t *testing.T) {
	cfg := testConfig()
	p := buildPod(cfg, 4, 9, "session-4-abcdef", "claude-opus-5-5", "plan")
	spec := p.Spec

	if p.Labels[LabelApp] != AppValue || p.Labels[LabelThread] != "4" || p.Labels[LabelSession] != "9" {
		t.Errorf("labels = %v", p.Labels)
	}
	if spec.RestartPolicy != corev1.RestartPolicyNever {
		t.Error("restartPolicy is not Never: a crashed agent-host must end its session")
	}
	if spec.AutomountServiceAccountToken == nil || *spec.AutomountServiceAccountToken {
		t.Error("the ServiceAccount token is mounted")
	}
	if spec.EnableServiceLinks == nil || *spec.EnableServiceLinks {
		t.Error("service links are on")
	}
	if spec.ServiceAccountName != "agent-hub-session" {
		t.Errorf("serviceAccountName = %q", spec.ServiceAccountName)
	}
	psc := spec.SecurityContext
	if psc == nil || !*psc.RunAsNonRoot || *psc.RunAsUser != 1000 || psc.SeccompProfile.Type != corev1.SeccompProfileTypeRuntimeDefault {
		t.Errorf("pod security context = %+v", psc)
	}
	if len(spec.Containers) != 1 {
		t.Fatalf("%d containers", len(spec.Containers))
	}
	c := spec.Containers[0]
	sc := c.SecurityContext
	if *sc.AllowPrivilegeEscalation || !*sc.ReadOnlyRootFilesystem || len(sc.Capabilities.Drop) != 1 || sc.Capabilities.Drop[0] != "ALL" {
		t.Errorf("container security context = %+v", sc)
	}
	if c.Image != cfg.Image {
		t.Errorf("image = %q", c.Image)
	}
	if c.Resources.Limits.Memory().String() != "8Gi" || c.Resources.Requests.Cpu().String() != "250m" {
		t.Errorf("resources = %+v", c.Resources)
	}

	env := map[string]corev1.EnvVar{}
	for _, e := range c.Env {
		env[e.Name] = e
		if strings.Contains(strings.ToUpper(e.Name), "OAUTH") || e.Name == "CLAUDE_CODE_OAUTH_TOKEN" {
			t.Errorf("the pod gets %s", e.Name)
		}
	}
	for _, name := range []string{"SESSION_TOKEN", "ANTHROPIC_AUTH_TOKEN"} {
		ref := env[name].ValueFrom
		if ref == nil || ref.SecretKeyRef == nil || ref.SecretKeyRef.Name != p.Name || ref.SecretKeyRef.Key != secretTokenKey {
			t.Errorf("%s does not come from the session's Secret: %+v", name, env[name])
		}
	}
	want := map[string]string{
		"CONTROLLER_URL":     "ws://agent-hub.agent-hub.svc:8081/session/ws",
		"ANTHROPIC_BASE_URL": "http://agent-hub.agent-hub.svc:8081/anthropic",
		"GIT_BOT_NAME":       cfg.GitBotName,
		"GIT_BOT_EMAIL":      cfg.GitBotEmail,
		"MODEL":              "claude-opus-5-5",
		"START_MODE":         "plan",
	}
	for k, v := range want {
		if env[k].Value != v {
			t.Errorf("%s = %q, want %q", k, env[k].Value, v)
		}
	}
	if _, ok := env["GITHUB_PROXY_URL"]; ok {
		t.Error("GITHUB_PROXY_URL set without the github-proxy")
	}
	if _, ok := env["MODEL"]; !ok {
		t.Error("MODEL missing")
	}
	if m := buildPod(cfg, 4, 9, "x", "", ""); len(m.Spec.Containers[0].Env) != len(c.Env)-2 {
		t.Error("an empty model or mode still sets MODEL or START_MODE")
	}

	mounts := map[string]string{}
	for _, m := range c.VolumeMounts {
		mounts[m.Name] = m.MountPath
	}
	if mounts["workspace"] != "/workspace" || mounts["tmp"] != "/tmp" || mounts["cache"] != "/cache" {
		t.Errorf("mounts = %v", mounts)
	}
	if claim := spec.Volumes[0].PersistentVolumeClaim; claim == nil || claim.ClaimName != "thread-4" {
		t.Errorf("workspace volume = %+v", spec.Volumes[0])
	}
}

func TestGitHubWiring(t *testing.T) {
	cfg := testConfig()
	cfg.GitHubOwner = "octo-cat"
	env := map[string]string{}
	for _, e := range buildPod(cfg, 4, 9, "x", "", "").Spec.Containers[0].Env {
		env[e.Name] = e.Value
	}
	if env["GITHUB_PROXY_URL"] != "http://agent-hub.agent-hub.svc:8081/github" || env["GITHUB_OWNER"] != "octo-cat" {
		t.Errorf("env = %v", env)
	}
}

func TestKubeViewMountsTheToken(t *testing.T) {
	cfg := testConfig()
	cfg.KubeView = true
	p := buildPod(cfg, 4, 9, "session-4-abcdef", "", "")
	if a := p.Spec.AutomountServiceAccountToken; a == nil || !*a {
		t.Error("KubeView on, but the ServiceAccount token is not mounted")
	}
	if p.Spec.ServiceAccountName != "agent-hub-session" {
		t.Errorf("serviceAccountName = %q", p.Spec.ServiceAccountName)
	}
}

func TestSecretAndPVC(t *testing.T) {
	cfg := testConfig()
	s := buildSecret(cfg, 4, 9, "session-4-abcdef", "tok")
	if s.Name != "session-4-abcdef" || string(s.Data[secretTokenKey]) != "tok" || s.Labels[LabelSession] != "9" {
		t.Errorf("secret = %+v", s)
	}
	pvc := buildPVC(cfg, 4)
	if pvc.Name != "thread-4" || *pvc.Spec.StorageClassName != "truenas-nfs-sandbox" || pvc.Labels[LabelThread] != "4" {
		t.Errorf("pvc = %+v", pvc)
	}
	if got := pvc.Spec.Resources.Requests.Storage().String(); got != "10Gi" {
		t.Errorf("size = %s", got)
	}
	if _, ok := pvc.Labels[LabelSession]; ok {
		t.Error("the workspace is labelled with a session, but outlives it")
	}
}
