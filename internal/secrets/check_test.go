package secrets

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jcwearn/agent-hub/internal/github"
)

const esPath = "apps/demo/externalsecret.yaml"

const demoES = `apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  name: demo-app
  namespace: demo
spec:
  refreshInterval: 1h
  secretStoreRef:
    kind: ClusterSecretStore
    name: bitwarden
  target:
    name: demo-app
  data:
    - secretKey: TOKEN
      remoteRef:
        key: demo.demo-app.TOKEN
`

const demoKust = `apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - deployment.yaml
  - externalsecret.yaml
`

// second is another ExternalSecret in the same namespace, for
// multi-document files.
const second = `apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  name: demo-db
  namespace: demo
spec:
  secretStoreRef:
    kind: ClusterSecretStore
    name: bitwarden
  data:
    - secretKey: password
      remoteRef:
        key: demo.demo-db.password
`

// fixture is a branch that adds esPath and lists it in its kustomization.
func fixture(es string, mods ...func(*Files)) Files {
	f := Files{
		Commit:    "head1",
		MergeBase: "base1",
		Changed: []github.Changed{
			{Path: esPath, Status: "added"},
			{Path: "apps/demo/kustomization.yaml", Status: "modified"},
		},
		ExternalSecret: []byte(es),
		Kustomizations: map[string][]byte{"apps/demo/kustomization.yaml": []byte(demoKust)},
		ChangedContent: map[string][]byte{esPath: []byte(es), "apps/demo/kustomization.yaml": []byte(demoKust)},
	}
	for _, m := range mods {
		m(&f)
	}
	return f
}

func replace(from, to string) string { return strings.Replace(demoES, from, to, 1) }

func kust(k string) func(*Files) {
	return func(f *Files) {
		f.Kustomizations["apps/demo/kustomization.yaml"] = []byte(k)
		f.ChangedContent["apps/demo/kustomization.yaml"] = []byte(k)
	}
}

func changed(c ...github.Changed) func(*Files) {
	return func(f *Files) { f.Changed = append(f.Changed, c...) }
}

func TestCheckRefuses(t *testing.T) {
	keys := []string{"demo.demo-app.TOKEN"}
	cases := []struct {
		name  string
		path  string
		keys  []string
		files Files
		want  string
	}{
		{"parent segment", "apps/../demo/x.yaml", keys, fixture(demoES), "clean"},
		{"absolute", "/apps/demo/x.yaml", keys, fixture(demoES), "relative"},
		{"dot segment", "apps/./demo/x.yaml", keys, fixture(demoES), "clean"},
		{"empty segment", "apps//x.yaml", keys, fixture(demoES), "clean"},
		{"not yaml", "apps/demo/x.json", keys, fixture(demoES), ".yaml"},
		{"too deep", "a/b/c/d/e/f/g/h/x.yaml", keys, fixture(demoES), "levels"},
		{"odd character", "apps/demo/x y.yaml", keys, fixture(demoES), "relative"},

		{"missing key", "", nil, fixture(demoES), "not requested: [demo.demo-app.TOKEN]"},
		{"extra key", "", []string{"demo.demo-app.TOKEN", "demo.demo-app.OTHER"}, fixture(demoES), "not added by the branch: [demo.demo-app.OTHER]"},
		{"repeated key", "", []string{"demo.demo-app.TOKEN", "demo.demo-app.TOKEN"}, fixture(demoES), "twice"},
		{"bad requested key", "", []string{"demo.TOKEN"}, fixture(demoES), "Bitwarden name"},
		{"nothing added", "", keys, fixture(demoES, func(f *Files) { f.Base = []byte(demoES) }), "adds no key"},

		{"store kind omitted", "", keys, fixture(replace("    kind: ClusterSecretStore\n", "")), "written out"},
		{"namespaced store", "", keys, fixture(replace("kind: ClusterSecretStore", "kind: SecretStore")), "ClusterSecretStore"},
		{"wrong store", "", keys, fixture(replace("name: bitwarden\n", "name: vault\n")), "bitwarden or bitwarden-cloudflare"},
		{"dataFrom", "", keys, fixture(replace("  data:\n", "  dataFrom:\n    - find:\n        name:\n          regexp: .x\n  data:\n")), "dataFrom"},
		{"generatorRef", "", keys, fixture(demoES + "      sourceRef:\n        generatorRef:\n          kind: Password\n          name: x\n"), "generator"},
		{"sourceRef to another store", "", keys, fixture(demoES + "      sourceRef:\n        storeRef:\n          kind: ClusterSecretStore\n          name: vault\n"), "sourceRef.storeRef.name"},
		{"sourceRef kind omitted", "", keys, fixture(demoES + "      sourceRef:\n        storeRef:\n          name: bitwarden\n"), "written out"},
		{"no data", "", keys, fixture(strings.Split(demoES, "  data:")[0]), "no spec.data"},

		{"v1beta1", "", keys, fixture(replace("external-secrets.io/v1", "external-secrets.io/v1beta1")), "every document must be"},
		{"ClusterExternalSecret", "", keys, fixture(replace("kind: ExternalSecret", "kind: ClusterExternalSecret")), "every document must be"},
		{"stray store document", "", keys, fixture(demoES + "---\napiVersion: external-secrets.io/v1\nkind: SecretStore\nmetadata:\n  name: bitwarden\n"), "every document must be"},
		{"no ExternalSecret", "", keys, fixture("# nothing\n"), "holds no ExternalSecret"},
		{"list document", "", keys, fixture("- a\n- b\n"), "not a mapping"},

		{"duplicate YAML key", "", keys, fixture(replace("        key: demo.demo-app.TOKEN\n", "        key: demo.demo-app.TOKEN\n        key: other.x.y\n")), "document 1"},
		{"marker with content", "", keys, fixture(demoES + "--- # second\n" + second), "exactly ---"},
		{"document end", "", keys, fixture(demoES + "...\n"), "exactly ---"},
		{"directive", "", keys, fixture("%YAML 1.2\n---\n" + demoES), "exactly ---"},
		{"carriage return", "", keys, fixture(strings.ReplaceAll(demoES, "\n", "\r\n")), "printable ASCII"},
		{"tab", "", keys, fixture(replace("  refreshInterval: 1h", "  refreshInterval:\t1h")), "printable ASCII"},
		{"non-ASCII", "", keys, fixture(replace("name: demo-app\n", "name: demo-аpp\n")), "printable ASCII"},
		{"anchor", "", keys, fixture(replace("  target:", "  target: &t")), "anchors"},
		{"alias", "", keys, fixture(replace("    name: demo-app\n  data", "    name: *t\n  data")), "anchors"},
		{"merge key", "", keys, fixture(replace("    name: demo-app\n  data", "    <<: {}\n  data")), "anchors"},
		{"tag", "", keys, fixture(replace("name: demo-app\n", "name: !!str demo-app\n")), "anchors"},
		{"oversize", "", keys, fixture(demoES + "#" + strings.Repeat("x", maxFile) + "\n"), "larger"},
		{"non-string key", "", keys, fixture(replace("key: demo.demo-app.TOKEN", "key: 12")), "remoteRef.key"},

		{"substituted key", "", []string{"demo.demo-app.${X}"}, fixture(replace("demo.demo-app.TOKEN", "demo.demo-app.${X}")), "remoteRef.key"},
		{"two-segment key", "", []string{"demo.TOKEN"}, fixture(replace("demo.demo-app.TOKEN", "demo.TOKEN")), "remoteRef.key"},
		{"four-segment key", "", []string{"demo.a.b.c"}, fixture(replace("demo.demo-app.TOKEN", "demo.a.b.c")), "remoteRef.key"},
		{"substituted name", "", keys, fixture(replace("  name: demo-app\n  namespace", "  name: ${APP}\n  namespace")), "metadata.name"},
		{"substituted target", "", keys, fixture(replace("    name: demo-app\n  data", "    name: ${APP}\n  data")), "spec.target.name"},
		{"no secretKey", "", keys, fixture(replace("    - secretKey: TOKEN\n      remoteRef:", "    - remoteRef:")), "secretKey"},

		{"kustomization disagrees", "", keys, fixture(demoES, kust(demoKust+"namespace: other\n")), "sets other"},
		{"kustomizations disagree", "", keys, fixture(replace("  namespace: demo\n", ""), kust(demoKust+"namespace: demo\n"), func(f *Files) {
			f.Kustomizations["apps/kustomization.yaml"] = []byte("apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nnamespace: other\n")
		}), "demo and other"},
		{"no namespace", "", keys, fixture(replace("  namespace: demo\n", "")), "no namespace"},
		{"bad namespace", "", keys, fixture(replace("namespace: demo", "namespace: Demo_1")), "DNS label"},
		{"two kustomization names", "", keys, fixture(demoES, func(f *Files) { f.Kustomizations["apps/demo/kustomization.yml"] = []byte(demoKust) }), "both in one directory"},
		{"multi-document kustomization", "", keys, fixture(demoES, kust(demoKust+"---\n"+demoKust)), "one YAML document"},
		{"documents in two namespaces", "", []string{"demo.demo-app.TOKEN", "other.demo-db.password"}, fixture(demoES + "---\n" + strings.ReplaceAll(second, "demo", "other")), "different namespaces"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := tc.path
			if p == "" {
				p = esPath
			}
			_, err := Check(Request{Path: p, Keys: tc.keys}, tc.files)
			var r *Refusal
			if !errors.As(err, &r) {
				t.Fatalf("Check = %v; want a refusal", err)
			}
			if !strings.Contains(r.Reason, tc.want) {
				t.Errorf("refusal %q; want it to mention %q", r.Reason, tc.want)
			}
		})
	}
}

func TestCheckAccepts(t *testing.T) {
	cfKey := "      sourceRef:\n        storeRef:\n          kind: ClusterSecretStore\n          name: bitwarden-cloudflare\n"
	cases := []struct {
		name  string
		path  string
		keys  []string
		files Files
		// want maps each added key to "" for own, or a text one of its
		// reasons must contain.
		want map[string]string
	}{
		{"own", "", []string{"demo.demo-app.TOKEN"}, fixture(demoES), map[string]string{"demo.demo-app.TOKEN": ""}},
		{"multi-document", "", []string{"demo.demo-app.TOKEN", "demo.demo-db.password"}, fixture(demoES + "---\n" + second), map[string]string{"demo.demo-app.TOKEN": "", "demo.demo-db.password": ""}},
		{"empty documents", "", []string{"demo.demo-app.TOKEN"}, fixture("---\n# header\n---\n" + demoES + "---\n"), map[string]string{"demo.demo-app.TOKEN": ""}},
		{"namespace from kustomization", "", []string{"demo.demo-app.TOKEN"}, fixture(replace("  namespace: demo\n", ""), kust(demoKust+"namespace: demo\n")), map[string]string{"demo.demo-app.TOKEN": ""}},
		{"namespace in both, agreeing", "", []string{"demo.demo-app.TOKEN"}, fixture(demoES, kust(demoKust+"namespace: demo\n")), map[string]string{"demo.demo-app.TOKEN": ""}},
		{"key added to an existing file", "", []string{"demo.demo-db.password"}, fixture(demoES+"---\n"+second, func(f *Files) {
			f.Base = []byte(demoES)
			f.Changed = []github.Changed{{Path: esPath, Status: "modified"}}
		}), map[string]string{"demo.demo-db.password": ""}},
		{"existing key moved to Cloudflare is new", "", []string{"demo.demo-app.TOKEN"}, fixture(demoES+cfKey, func(f *Files) { f.Base = []byte(demoES) }), map[string]string{"demo.demo-app.TOKEN": "Cloudflare"}},
		{"unparseable base counts as empty", "", []string{"demo.demo-app.TOKEN"}, fixture(demoES, func(f *Files) { f.Base = []byte("\tbroken") }), map[string]string{"demo.demo-app.TOKEN": ""}},
		{"same key read twice", "", []string{"demo.demo-app.TOKEN"}, fixture(demoES + "    - secretKey: TOKEN2\n      remoteRef:\n        key: demo.demo-app.TOKEN\n"), map[string]string{"demo.demo-app.TOKEN": ""}},
		{"labels and annotations", "", []string{"demo.demo-app.TOKEN"}, fixture(replace("    name: demo-app\n  data", "    name: demo-app\n    creationPolicy: Owner\n    template:\n      type: Opaque\n      metadata:\n        annotations:\n          a/b: \"x\"\n  data")), map[string]string{"demo.demo-app.TOKEN": ""}},

		{"shared", "", []string{"shared.backup.KEY"}, fixture(replace("demo.demo-app.TOKEN", "shared.backup.KEY")), map[string]string{"shared.backup.KEY": "shared credential"}},
		{"namespace named shared", "apps/shared/externalsecret.yaml", []string{"shared.backup.KEY"}, fixture(strings.ReplaceAll(replace("demo.demo-app.TOKEN", "shared.backup.KEY"), "namespace: demo", "namespace: shared"), func(f *Files) {
			f.Kustomizations = map[string][]byte{}
			f.Changed = []github.Changed{{Path: "apps/shared/externalsecret.yaml", Status: "added"}}
			f.ChangedContent = map[string][]byte{"apps/shared/externalsecret.yaml": f.ExternalSecret}
		}), map[string]string{"shared.backup.KEY": "shared credential"}},
		{"another namespace", "", []string{"other.app.KEY"}, fixture(replace("demo.demo-app.TOKEN", "other.app.KEY")), map[string]string{"other.app.KEY": "belongs to namespace other"}},
		{"Cloudflare store", "", []string{"demo.demo-app.TOKEN"}, fixture(replace("name: bitwarden\n", "name: bitwarden-cloudflare\n")), map[string]string{"demo.demo-app.TOKEN": "Cloudflare"}},
		{"Cloudflare per item", "", []string{"demo.demo-app.TOKEN", "demo.demo-app.R2"}, fixture(demoES + "    - secretKey: R2\n      remoteRef:\n        key: demo.demo-app.R2\n" + cfKey), map[string]string{"demo.demo-app.TOKEN": "", "demo.demo-app.R2": "Cloudflare"}},
		{"infrastructure", "infrastructure/demo/externalsecret.yaml", []string{"demo.demo-app.TOKEN"}, fixture(demoES, func(f *Files) { f.Kustomizations = map[string][]byte{} }), map[string]string{"demo.demo-app.TOKEN": "outside apps/demo/"}},
		{"directory is not the namespace", "apps/other/externalsecret.yaml", []string{"demo.demo-app.TOKEN"}, fixture(demoES, func(f *Files) { f.Kustomizations = map[string][]byte{} }), map[string]string{"demo.demo-app.TOKEN": "outside apps/demo/"}},
		{"nested under apps", "apps/demo/sub/externalsecret.yaml", []string{"demo.demo-app.TOKEN"}, fixture(demoES), map[string]string{"demo.demo-app.TOKEN": "outside apps/demo/"}},
		{"change outside", "", []string{"demo.demo-app.TOKEN"}, fixture(demoES, changed(github.Changed{Path: "clusters/prod/apps.yaml", Status: "modified"})), map[string]string{"demo.demo-app.TOKEN": "also changes clusters/prod/apps.yaml"}},
		{"rename from outside", "", []string{"demo.demo-app.TOKEN"}, fixture(demoES, changed(github.Changed{Path: "apps/demo/x.yaml", PreviousPath: "apps/victim/x.yaml", Status: "renamed"})), map[string]string{"demo.demo-app.TOKEN": "also changes apps/victim/x.yaml"}},
		{"Flux file inside", "", []string{"demo.demo-app.TOKEN"}, fixture(demoES, changed(github.Changed{Path: "apps/demo/flux.yaml", Status: "added"}), func(f *Files) {
			f.ChangedContent["apps/demo/flux.yaml"] = []byte("apiVersion: kustomize.toolkit.fluxcd.io/v1\nkind: Kustomization\n")
		}), map[string]string{"demo.demo-app.TOKEN": "mentions fluxcd.io"}},
		{"nested kustomization inside", "", []string{"demo.demo-app.TOKEN"}, fixture(demoES, changed(github.Changed{Path: "apps/demo/sub/kustomization.yaml", Status: "added"}), func(f *Files) {
			f.ChangedContent["apps/demo/sub/kustomization.yaml"] = []byte(demoKust)
		}), map[string]string{"demo.demo-app.TOKEN": "nested kustomization"}},
		{"changed file not read", "", []string{"demo.demo-app.TOKEN"}, fixture(demoES, changed(github.Changed{Path: "apps/demo/x.yaml", Status: "added"})), map[string]string{"demo.demo-app.TOKEN": "not read"}},
		{"too many changes", "", []string{"demo.demo-app.TOKEN"}, fixture(demoES, func(f *Files) {
			for range maxChanged {
				f.Changed = append(f.Changed, github.Changed{Path: "apps/demo/x.yaml", Status: "added"})
			}
		}), map[string]string{"demo.demo-app.TOKEN": "more than"}},
		{"removed file inside is fine", "", []string{"demo.demo-app.TOKEN"}, fixture(demoES, changed(github.Changed{Path: "apps/demo/old.yaml", Status: "removed"})), map[string]string{"demo.demo-app.TOKEN": ""}},
		{"patches", "", []string{"demo.demo-app.TOKEN"}, fixture(demoES, kust(demoKust+"patches:\n  - path: p.yaml\n")), map[string]string{"demo.demo-app.TOKEN": "uses patches"}},
		{"components", "", []string{"demo.demo-app.TOKEN"}, fixture(demoES, kust(demoKust+"components:\n  - ../c\n")), map[string]string{"demo.demo-app.TOKEN": "uses components"}},
		{"non-local resource", "", []string{"demo.demo-app.TOKEN"}, fixture(demoES, kust(demoKust+"  - ../victim\n")), map[string]string{"demo.demo-app.TOKEN": "pulls in ../victim"}},
		{"remote resource", "", []string{"demo.demo-app.TOKEN"}, fixture(demoES, kust(demoKust+"  - https://example.com/x.yaml\n")), map[string]string{"demo.demo-app.TOKEN": "pulls in https"}},
		{"Component kind", "", []string{"demo.demo-app.TOKEN"}, fixture(demoES, kust(strings.Replace(demoKust, "kind: Kustomization", "kind: Component", 1))), map[string]string{"demo.demo-app.TOKEN": "not a Kustomization"}},
		{"kustomization above", "", []string{"demo.demo-app.TOKEN"}, fixture(demoES, func(f *Files) {
			f.Kustomizations["apps/kustomization.yaml"] = []byte("apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nreplacements: []\n")
		}), map[string]string{"demo.demo-app.TOKEN": "apps/kustomization.yaml uses replacements"}},
		{"creationPolicy Merge", "", []string{"demo.demo-app.TOKEN"}, fixture(replace("    name: demo-app\n  data", "    name: demo-app\n    creationPolicy: Merge\n  data")), map[string]string{"demo.demo-app.TOKEN": "spec.target.creationPolicy: Merge"}},
		{"service account token", "", []string{"demo.demo-app.TOKEN"}, fixture(replace("    name: demo-app\n  data", "    name: demo-app\n    template:\n      type: kubernetes.io/service-account-token\n  data")), map[string]string{"demo.demo-app.TOKEN": "spec.target.template.type"}},
		{"templateFrom", "", []string{"demo.demo-app.TOKEN"}, fixture(replace("    name: demo-app\n  data", "    name: demo-app\n    template:\n      templateFrom:\n        - configMap:\n            name: x\n  data")), map[string]string{"demo.demo-app.TOKEN": "spec.target.template.templateFrom"}},
		{"remoteRef property", "", []string{"demo.demo-app.TOKEN"}, fixture(demoES + "        property: inner\n"), map[string]string{"demo.demo-app.TOKEN": "spec.data[].remoteRef.property"}},
		{"deletionPolicy", "", []string{"demo.demo-app.TOKEN"}, fixture(replace("    name: demo-app\n  data", "    name: demo-app\n    deletionPolicy: Delete\n  data")), map[string]string{"demo.demo-app.TOKEN": "spec.target.deletionPolicy"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := tc.path
			if p == "" {
				p = esPath
			}
			res, err := Check(Request{Path: p, Keys: tc.keys}, tc.files)
			if err != nil {
				t.Fatalf("Check: %v", err)
			}
			if res.Commit != "head1" || res.MergeBase != "base1" {
				t.Errorf("commits = %s, %s", res.Commit, res.MergeBase)
			}
			if len(res.Keys) != len(tc.want) {
				t.Fatalf("keys = %+v; want %v", res.Keys, tc.want)
			}
			anyApproval := false
			for _, k := range res.Keys {
				want, ok := tc.want[k.Name]
				if !ok {
					t.Errorf("unexpected key %s", k.Name)
					continue
				}
				switch {
				case want == "" && (k.Class != Own || len(k.Reasons) > 0):
					t.Errorf("%s = %s %v; want own", k.Name, k.Class, k.Reasons)
				case want != "" && (k.Class != Approval || !slices.ContainsFunc(k.Reasons, func(r string) bool { return strings.Contains(r, want) })):
					t.Errorf("%s = %s %v; want approval for %q", k.Name, k.Class, k.Reasons, want)
				}
				anyApproval = anyApproval || k.Class == Approval
			}
			if res.Approval() != anyApproval {
				t.Errorf("Approval() = %v", res.Approval())
			}
		})
	}
}

func TestCheckResult(t *testing.T) {
	res, err := Check(Request{Path: esPath, Keys: []string{"demo.demo-app.TOKEN", "demo.demo-db.password"}}, fixture(demoES+"---\n"+second))
	if err != nil {
		t.Fatal(err)
	}
	if res.Namespace != "demo" || !slices.Equal(res.Names, []string{"demo-app", "demo-db"}) {
		t.Errorf("result = %+v", res)
	}
	if res.Keys[0].Store != "bitwarden" {
		t.Errorf("store = %s", res.Keys[0].Store)
	}
}

func TestKustomizationPaths(t *testing.T) {
	got := kustomizationPaths("apps/demo/externalsecret.yaml")
	want := []string{
		"apps/demo/kustomization.yaml", "apps/demo/kustomization.yml", "apps/demo/Kustomization",
		"apps/kustomization.yaml", "apps/kustomization.yml", "apps/Kustomization",
		"kustomization.yaml", "kustomization.yml", "Kustomization",
	}
	if !slices.Equal(got, want) {
		t.Errorf("kustomizationPaths = %v", got)
	}
}
