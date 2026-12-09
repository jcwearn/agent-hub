package sessions

import (
	"strconv"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Labels on every session pod, Secret and workspace PVC. The NetworkPolicy
// admits the controller's session port from pods labelled app=agent-hub-session.
const (
	LabelApp     = "app"
	LabelThread  = "agent-hub/thread"
	LabelSession = "agent-hub/session"
	AppValue     = "agent-hub-session"
)

// secretTokenKey is the session token's key in its Secret.
const secretTokenKey = "SESSION_TOKEN"

// uid is the session image's user (the node image's `node`).
const uid = int64(1000)

// PVCName names a thread's workspace. It belongs to the thread, so every
// session of the thread mounts the same one.
func PVCName(threadID int64) string {
	return "thread-" + strconv.FormatInt(threadID, 10)
}

func labels(threadID int64) map[string]string {
	return map[string]string{LabelApp: AppValue, LabelThread: strconv.FormatInt(threadID, 10)}
}

func sessionLabels(threadID, sessionID int64) map[string]string {
	l := labels(threadID)
	l[LabelSession] = strconv.FormatInt(sessionID, 10)
	return l
}

func buildPVC(cfg Config, threadID int64) *corev1.PersistentVolumeClaim {
	class := cfg.StorageClass
	return &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: PVCName(threadID), Namespace: cfg.Namespace, Labels: labels(threadID)},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes:      []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			StorageClassName: &class,
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceStorage: cfg.WorkspaceSize},
			},
		},
	}
}

// buildSecret holds the session's bearer token. It is a Secret rather than a
// literal in the pod's env so it never appears in the pod spec, which anyone
// who can read pods could see.
func buildSecret(cfg Config, threadID, sessionID int64, pod, token string) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: pod, Namespace: cfg.Namespace, Labels: sessionLabels(threadID, sessionID)},
		Type:       corev1.SecretTypeOpaque,
		Data:       map[string][]byte{secretTokenKey: []byte(token)},
	}
}

// buildPod is the session pod: agent-host under Pod Security "restricted", the
// workspace PVC as HOME and cwd, and the session token as its only credential.
// The OAuth token and GitHub tokens never appear here: the CLI, gh and git go
// through the controller's proxies. The ServiceAccount token, which can only
// read the cluster, is mounted only with KubeView; the kubelet projects it
// short-lived and rotates it.
func buildPod(cfg Config, threadID, sessionID int64, name, model, mode string) *corev1.Pod {
	no, yes := false, true
	automount := cfg.KubeView
	id := uid
	grace := int64(10)
	tokenEnv := func(env string) corev1.EnvVar {
		return corev1.EnvVar{Name: env, ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{
			LocalObjectReference: corev1.LocalObjectReference{Name: name},
			Key:                  secretTokenKey,
		}}}
	}
	env := []corev1.EnvVar{
		{Name: "CONTROLLER_URL", Value: cfg.relayURL()},
		{Name: "ANTHROPIC_BASE_URL", Value: cfg.proxyURL()},
		tokenEnv("SESSION_TOKEN"),
		tokenEnv("ANTHROPIC_AUTH_TOKEN"),
		{Name: "GIT_BOT_NAME", Value: cfg.GitBotName},
		{Name: "GIT_BOT_EMAIL", Value: cfg.GitBotEmail},
	}
	if cfg.GitHubOwner != "" {
		env = append(env,
			corev1.EnvVar{Name: "GITHUB_PROXY_URL", Value: cfg.githubURL()},
			corev1.EnvVar{Name: "GITHUB_OWNER", Value: cfg.GitHubOwner})
	}
	if model != "" {
		env = append(env, corev1.EnvVar{Name: "MODEL", Value: model})
	}
	if mode != "" {
		env = append(env, corev1.EnvVar{Name: "START_MODE", Value: mode})
	}
	l := sessionLabels(threadID, sessionID)

	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: cfg.Namespace, Labels: l},
		Spec: corev1.PodSpec{
			RestartPolicy:                 corev1.RestartPolicyNever,
			ServiceAccountName:            cfg.ServiceAccount,
			AutomountServiceAccountToken:  &automount,
			EnableServiceLinks:            &no,
			TerminationGracePeriodSeconds: &grace,
			SecurityContext: &corev1.PodSecurityContext{
				RunAsNonRoot:   &yes,
				RunAsUser:      &id,
				RunAsGroup:     &id,
				FSGroup:        &id,
				SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
			},
			TopologySpreadConstraints: []corev1.TopologySpreadConstraint{{
				MaxSkew:           1,
				TopologyKey:       "kubernetes.io/hostname",
				WhenUnsatisfiable: corev1.ScheduleAnyway,
				LabelSelector:     &metav1.LabelSelector{MatchLabels: map[string]string{LabelApp: AppValue}},
			}},
			Containers: []corev1.Container{{
				Name:  "agent-host",
				Image: cfg.Image,
				Env:   env,
				VolumeMounts: []corev1.VolumeMount{
					{Name: "workspace", MountPath: "/workspace"},
					{Name: "tmp", MountPath: "/tmp"},
					// Go, npm and lint caches (see the session Dockerfile), off the NFS PVC.
					{Name: "cache", MountPath: "/cache"},
				},
				SecurityContext: &corev1.SecurityContext{
					AllowPrivilegeEscalation: &no,
					ReadOnlyRootFilesystem:   &yes,
					Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
				},
				Resources: corev1.ResourceRequirements{
					Requests: corev1.ResourceList{
						corev1.ResourceCPU:              resource.MustParse("250m"),
						corev1.ResourceMemory:           resource.MustParse("512Mi"),
						corev1.ResourceEphemeralStorage: resource.MustParse("1Gi"),
					},
					Limits: corev1.ResourceList{
						corev1.ResourceCPU:              resource.MustParse("4"),
						corev1.ResourceMemory:           resource.MustParse("8Gi"),
						corev1.ResourceEphemeralStorage: resource.MustParse("8Gi"),
					},
				},
			}},
			Volumes: []corev1.Volume{
				{Name: "workspace", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{
					ClaimName: PVCName(threadID),
				}}},
				{Name: "tmp", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
				{Name: "cache", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
			},
		},
	}
}
