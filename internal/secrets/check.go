package secrets

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"sigs.k8s.io/yaml"
)

// Refusal is a request the check turns down. Its message is for the agent,
// which can fix the file and ask again.
type Refusal struct{ Reason string }

func (r *Refusal) Error() string { return r.Reason }

func refuse(format string, a ...any) *Refusal {
	return &Refusal{Reason: fmt.Sprintf(format, a...)}
}

// Class is how a key's card is raised.
type Class string

const (
	// Own keys go straight to Created or Declined.
	Own Class = "own"
	// Approval keys need approving first.
	Approval Class = "approval"
)

// Key is one Bitwarden name the branch adds.
type Key struct {
	Name  string `json:"name"`
	Store string `json:"store"`
	Class Class  `json:"class"`
	// Reasons say why a key needs approval; empty for an own key.
	Reasons []string `json:"reasons,omitempty"`
}

// Result is a request the check accepts.
type Result struct {
	// Repo is the repo's full name, set by Checker.
	Repo       string `json:"repo,omitempty"`
	Commit     string `json:"commit"`
	MergeBase  string `json:"merge_base"`
	MainCommit string `json:"main_commit"`
	// Digest is the sha256 of the ExternalSecret file, in hex.
	Digest    string `json:"digest"`
	Namespace string `json:"namespace"`
	// Names are the ExternalSecrets in the file.
	Names []string `json:"names"`
	Keys  []Key    `json:"keys"`
}

// Approval reports whether any key needs approving.
func (r Result) Approval() bool {
	return slices.ContainsFunc(r.Keys, func(k Key) bool { return k.Class == Approval })
}

const (
	maxFile  = 64 << 10
	maxDepth = 8
	// maxReasons is how many reasons a key lists before "and N more".
	maxReasons = 10

	storeMain       = "bitwarden"
	storeCloudflare = "bitwarden-cloudflare"
)

var (
	pathRe      = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
	identRe     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,39}$`)
	keyRe       = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+){2}$`)
	labelRe     = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
	subdomainRe = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)
	resourceRe  = regexp.MustCompile(`^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$`)
)

func checkPath(p string) error {
	if !pathRe.MatchString(p) || strings.HasPrefix(p, "/") {
		return refuse("the path %q must be relative and use only letters, digits, '.', '_', '-' and '/'", p)
	}
	segs := strings.Split(p, "/")
	for _, s := range segs {
		if s == "" || s == "." || s == ".." {
			return refuse("the path %q must be clean: no empty, '.' or '..' segments", p)
		}
	}
	if len(segs) > maxDepth {
		return refuse("the path %q is more than %d levels deep", p, maxDepth)
	}
	if !strings.HasSuffix(p, ".yaml") && !strings.HasSuffix(p, ".yml") {
		return refuse("the path %q must end in .yaml or .yml", p)
	}
	return nil
}

// documents splits a YAML file into its documents, each parsed to a JSON
// object (nil for an empty one). It refuses anything two YAML parsers might
// read differently: bytes outside printable ASCII and newline, anchors,
// aliases, tags, merge keys, directives and unusual document markers.
func documents(name string, b []byte) ([]map[string]any, error) {
	if len(b) > maxFile {
		return nil, refuse("%s is larger than %d KiB", name, maxFile>>10)
	}
	for i, c := range b {
		if c != '\n' && (c < 0x20 || c > 0x7e) {
			return nil, refuse("%s has a byte other than printable ASCII or a newline at offset %d", name, i)
		}
	}
	for _, s := range []string{"&", "*", "!", "<<"} {
		if bytes.Contains(b, []byte(s)) {
			return nil, refuse("%s contains %q; anchors, aliases, tags and merge keys are not accepted", name, s)
		}
	}
	var docs [][]byte
	var cur []byte
	for line := range strings.Lines(string(b)) {
		l := strings.TrimSuffix(line, "\n")
		switch {
		case l == "---":
			docs = append(docs, cur)
			cur = nil
			continue
		case strings.HasPrefix(l, "---"), strings.HasPrefix(l, "..."), strings.HasPrefix(l, "%"):
			return nil, refuse("%s has a line %q; separate documents with a line that is exactly ---", name, l)
		}
		cur = append(cur, line...)
	}
	docs = append(docs, cur)
	out := make([]map[string]any, 0, len(docs))
	for i, d := range docs {
		j, err := yaml.YAMLToJSONStrict(d)
		if err != nil {
			return nil, refuse("%s, document %d: %v", name, i+1, err)
		}
		var m map[string]any
		if err := json.Unmarshal(j, &m); err != nil {
			return nil, refuse("%s, document %d is not a mapping", name, i+1)
		}
		out = append(out, m)
	}
	return out, nil
}

// field is one level of an allowlist: the fields allowed in a mapping, a
// list's element shape, or a fixed value. A nil *field allows anything below.
type field struct {
	fields map[string]*field
	elem   *field
	value  string
}

var anything *field

func object(f map[string]*field) *field { return &field{fields: f} }
func list(e *field) *field              { return &field{elem: e} }
func exactly(v string) *field           { return &field{value: v} }

var storeRefFields = object(map[string]*field{"kind": anything, "name": anything})

// externalSecretFields is what an ExternalSecret may use without its keys
// needing approval.
var externalSecretFields = object(map[string]*field{
	"apiVersion": anything,
	"kind":       anything,
	"metadata": object(map[string]*field{
		"name": anything, "namespace": anything, "labels": anything, "annotations": anything,
	}),
	"spec": object(map[string]*field{
		"refreshInterval": anything,
		"secretStoreRef":  storeRefFields,
		"target": object(map[string]*field{
			"name":           anything,
			"creationPolicy": exactly("Owner"),
			"template": object(map[string]*field{
				"type":     exactly("Opaque"),
				"metadata": object(map[string]*field{"labels": anything, "annotations": anything}),
			}),
		}),
		"data": list(object(map[string]*field{
			"secretKey": anything,
			"remoteRef": object(map[string]*field{"key": anything}),
			"sourceRef": object(map[string]*field{"storeRef": storeRefFields}),
		})),
	}),
})

// outside lists the places v goes beyond f, as dotted paths.
// maxQuoted is the longest a quoted piece of the file may be in a reason.
const maxQuoted = 80

// quoted is a key or value from the file, as it goes into a reason: quoted
// and escaped to ASCII, so it cannot pass for the check's own words, and
// cut to maxQuoted.
func quoted(v any) string {
	q := strconv.QuoteToASCII(fmt.Sprint(v))
	if len(q) > maxQuoted {
		q = q[:maxQuoted-4] + `..."`
	}
	return q
}

// fieldName is a key from the file, as it goes into a reason: bare if it is
// a short identifier, as every Kubernetes field is, else quoted.
func fieldName(k string) string {
	if identRe.MatchString(k) {
		return k
	}
	return quoted(k)
}

func outside(v any, f *field, at string, out *[]string) {
	if f == nil {
		return
	}
	switch {
	case f.value != "":
		if s, ok := v.(string); !ok || s != f.value {
			*out = append(*out, at+": "+quoted(v))
		}
	case f.elem != nil:
		l, ok := v.([]any)
		if !ok {
			*out = append(*out, at)
			return
		}
		for _, e := range l {
			outside(e, f.elem, at+"[]", out)
		}
	default:
		m, ok := v.(map[string]any)
		if !ok {
			*out = append(*out, at)
			return
		}
		for _, k := range sortedKeys(m) {
			sub := strings.TrimPrefix(at+"."+k, ".")
			next, ok := f.fields[k]
			if !ok {
				*out = append(*out, strings.TrimPrefix(at+"."+fieldName(k), "."))
				continue
			}
			outside(m[k], next, sub, out)
		}
	}
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// get walks m along keys; nil if anything on the way is missing or not a
// mapping.
func get(m map[string]any, keys ...string) any {
	var v any = m
	for _, k := range keys {
		mm, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = mm[k]
	}
	return v
}

// str is v as a string; ok is false for anything else, absent included.
func str(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

// item is one remoteRef the file reads.
type item struct {
	namespace, store, key string
}

// externalSecret is what the check takes from one ExternalSecret.
type externalSecret struct {
	name, namespace string
	items           []item // namespace not yet filled in
}

func storeName(ref any, what string) (string, error) {
	m, ok := ref.(map[string]any)
	if !ok {
		return "", refuse("%s must be a mapping", what)
	}
	kind, _ := str(m["kind"])
	name, _ := str(m["name"])
	if kind != "ClusterSecretStore" {
		return "", refuse("%s.kind must be ClusterSecretStore, written out (it defaults to SecretStore)", what)
	}
	if name != storeMain && name != storeCloudflare {
		return "", refuse("%s.name must be %s or %s", what, storeMain, storeCloudflare)
	}
	return name, nil
}

// parseExternalSecret checks one document's structure. It does not judge
// the fields outside the allowlist; Check does that.
func parseExternalSecret(name string, i int, d map[string]any) (externalSecret, error) {
	doc := fmt.Sprintf("%s, document %d", name, i+1)
	api, _ := str(d["apiVersion"])
	kind, _ := str(d["kind"])
	if api != "external-secrets.io/v1" || kind != "ExternalSecret" {
		return externalSecret{}, refuse("%s is %s %s; every document must be an external-secrets.io/v1 ExternalSecret", doc, api, kind)
	}
	var es externalSecret
	var ok bool
	if es.name, ok = str(get(d, "metadata", "name")); !ok || !isSubdomain(es.name) {
		return externalSecret{}, refuse("%s: metadata.name must be a DNS name", doc)
	}
	if ns := get(d, "metadata", "namespace"); ns != nil {
		if es.namespace, ok = str(ns); !ok || !labelRe.MatchString(es.namespace) {
			return externalSecret{}, refuse("%s: metadata.namespace must be a DNS label", doc)
		}
	}
	if t := get(d, "spec", "target", "name"); t != nil {
		if s, ok := str(t); !ok || !isSubdomain(s) {
			return externalSecret{}, refuse("%s: spec.target.name must be a DNS name", doc)
		}
	}
	if get(d, "spec", "dataFrom") != nil {
		return externalSecret{}, refuse("%s uses spec.dataFrom; list each key under spec.data instead", doc)
	}
	store, err := storeName(get(d, "spec", "secretStoreRef"), doc+": spec.secretStoreRef")
	if err != nil {
		return externalSecret{}, err
	}
	data, ok := get(d, "spec", "data").([]any)
	if !ok || len(data) == 0 {
		return externalSecret{}, refuse("%s has no spec.data", doc)
	}
	for j, e := range data {
		at := fmt.Sprintf("%s: spec.data[%d]", doc, j)
		m, ok := e.(map[string]any)
		if !ok {
			return externalSecret{}, refuse("%s must be a mapping", at)
		}
		if s, ok := str(m["secretKey"]); !ok || s == "" {
			return externalSecret{}, refuse("%s has no secretKey", at)
		}
		key, ok := str(get(m, "remoteRef", "key"))
		if !ok || !keyRe.MatchString(key) {
			return externalSecret{}, refuse("%s: remoteRef.key must be <namespace>.<secret>.<key> in letters, digits, '_' and '-'", at)
		}
		itemStore := store
		if src := m["sourceRef"]; src != nil {
			sm, ok := src.(map[string]any)
			if !ok {
				return externalSecret{}, refuse("%s.sourceRef must be a mapping", at)
			}
			if sm["generatorRef"] != nil {
				return externalSecret{}, refuse("%s uses sourceRef.generatorRef; generators are not accepted", at)
			}
			if itemStore, err = storeName(sm["storeRef"], at+".sourceRef.storeRef"); err != nil {
				return externalSecret{}, err
			}
		}
		es.items = append(es.items, item{store: itemStore, key: key})
	}
	return es, nil
}

func isSubdomain(s string) bool { return len(s) <= 253 && subdomainRe.MatchString(s) }

var kustomizationFields = map[string]bool{
	"apiVersion": true, "kind": true, "resources": true, "namespace": true, "configMapGenerator": true,
}

// kustomizations checks the kustomization files on the path. It returns the
// namespace they set ("" if none) and the reasons they make every key need
// approval.
func kustomizations(p string, files map[string][]byte) (namespace string, reasons []string, err error) {
	seen := map[string]string{}
	for _, kp := range kustomizationPaths(p) {
		b, ok := files[kp]
		if !ok {
			continue
		}
		dir := path.Dir(kp)
		if other, dup := seen[dir]; dup {
			return "", nil, refuse("%s and %s are both in one directory; kustomize refuses that", other, kp)
		}
		seen[dir] = kp
		docs, err := documents(kp, b)
		if err != nil {
			return "", nil, err
		}
		if len(docs) != 1 || docs[0] == nil {
			return "", nil, refuse("%s must be one YAML document", kp)
		}
		k := docs[0]
		for _, f := range sortedKeys(k) {
			if !kustomizationFields[f] {
				reasons = append(reasons, fmt.Sprintf("%s uses %s, which can rewrite the ExternalSecret", kp, fieldName(f)))
			}
		}
		if kind, _ := str(k["kind"]); kind != "Kustomization" {
			reasons = append(reasons, fmt.Sprintf("%s is not a Kustomization", kp))
		}
		if res, ok := k["resources"]; ok {
			l, ok := res.([]any)
			if !ok {
				reasons = append(reasons, fmt.Sprintf("%s has resources that are not a list", kp))
			}
			for _, r := range l {
				s, ok := str(r)
				if !ok || !resourceRe.MatchString(s) || slices.Contains(strings.Split(s, "/"), "..") {
					reasons = append(reasons, fmt.Sprintf("%s pulls in %s, from outside its directory", kp, quoted(r)))
				}
			}
		}
		if v, ok := k["namespace"]; ok {
			s, ok := str(v)
			if !ok || !labelRe.MatchString(s) {
				return "", nil, refuse("%s: namespace must be a DNS label", kp)
			}
			if namespace != "" && namespace != s {
				return "", nil, refuse("the kustomizations above the file set namespace %s and %s", namespace, s)
			}
			namespace = s
		}
	}
	return namespace, reasons, nil
}

// baseItems is what the file read at the merge base. A base file that no
// longer passes the checks counts as empty, so every key is new.
func baseItems(p string, b []byte, ns string) map[item]bool {
	out := map[item]bool{}
	if b == nil {
		return out
	}
	docs, err := documents(p, b)
	if err != nil {
		return out
	}
	for i, d := range docs {
		if d == nil {
			continue
		}
		es, err := parseExternalSecret(p, i, d)
		if err != nil {
			continue
		}
		n := es.namespace
		if n == "" {
			n = ns
		}
		for _, it := range es.items {
			it.namespace = n
			out[it] = true
		}
	}
	return out
}

// Check decides a request against files. An error is a *Refusal.
func Check(req Request, f Files) (Result, error) {
	if err := checkPath(req.Path); err != nil {
		return Result{}, err
	}
	docs, err := documents(req.Path, f.ExternalSecret)
	if err != nil {
		return Result{}, err
	}
	kustNS, fileReasons, err := kustomizations(req.Path, f.Kustomizations)
	if err != nil {
		return Result{}, err
	}

	var ess []externalSecret
	for i, d := range docs {
		if d == nil {
			continue
		}
		es, err := parseExternalSecret(req.Path, i, d)
		if err != nil {
			return Result{}, err
		}
		var extra []string
		outside(d, externalSecretFields, "", &extra)
		for _, e := range extra {
			fileReasons = append(fileReasons, fmt.Sprintf("%s uses %s", es.name, e))
		}
		ess = append(ess, es)
	}
	if len(ess) == 0 {
		return Result{}, refuse("%s holds no ExternalSecret", req.Path)
	}

	ns := kustNS
	for _, es := range ess {
		switch {
		case es.namespace == "" && kustNS == "":
			return Result{}, refuse("ExternalSecret %s has no namespace, and no kustomization above it sets one", es.name)
		case es.namespace == "":
		case kustNS != "" && es.namespace != kustNS:
			return Result{}, refuse("ExternalSecret %s says namespace %s, but a kustomization above it sets %s", es.name, es.namespace, kustNS)
		case ns != "" && es.namespace != ns:
			return Result{}, refuse("the ExternalSecrets in %s are in different namespaces (%s, %s)", req.Path, ns, es.namespace)
		default:
			ns = es.namespace
		}
	}

	sum := sha256.Sum256(f.ExternalSecret)
	res := Result{Commit: f.Commit, MergeBase: f.MergeBase, MainCommit: f.MainCommit, Digest: hex.EncodeToString(sum[:]), Namespace: ns}
	base := baseItems(req.Path, f.Base, ns)
	var added []item
	seen := map[item]bool{}
	for _, es := range ess {
		res.Names = append(res.Names, es.name)
		for _, it := range es.items {
			it.namespace = ns
			if base[it] || seen[it] {
				continue
			}
			seen[it] = true
			added = append(added, it)
		}
	}
	if len(added) == 0 {
		return Result{}, refuse("%s adds no key on this branch; there is nothing new to create", req.Path)
	}

	if err := matchRequested(req.Keys, added); err != nil {
		return Result{}, err
	}

	branchReasons := locationReasons(req.Path, ns, f)
	inUse := map[string][]string{}
	if len(branchReasons) == 0 {
		var scanReasons []string
		inUse, scanReasons = mainReasons(ns, added, f)
		branchReasons = scanReasons
	}
	for _, it := range added {
		k := Key{Name: it.key, Store: it.store}
		if it.store == storeCloudflare {
			k.Reasons = append(k.Reasons, "read from the Cloudflare project (written by cloudflare-infra)")
		}
		prefix, _, _ := strings.Cut(it.key, ".")
		switch {
		case prefix == "shared":
			k.Reasons = append(k.Reasons, "shared credential")
		case prefix != ns:
			k.Reasons = append(k.Reasons, fmt.Sprintf("belongs to namespace %s", prefix))
		}
		for _, p := range inUse[it.key] {
			k.Reasons = append(k.Reasons, "already used in "+strconv.QuoteToASCII(p)+" on main")
		}
		k.Reasons = append(k.Reasons, branchReasons...)
		k.Reasons = append(k.Reasons, fileReasons...)
		if len(k.Reasons) > maxReasons {
			k.Reasons = append(k.Reasons[:maxReasons:maxReasons], fmt.Sprintf("and %d more", len(k.Reasons)-maxReasons))
		}
		k.Class = Own
		if len(k.Reasons) > 0 {
			k.Class = Approval
		}
		res.Keys = append(res.Keys, k)
	}
	return res, nil
}

// matchRequested refuses unless the requested keys are exactly the added
// ones.
func matchRequested(requested []string, added []item) error {
	want := map[string]bool{}
	for _, it := range added {
		want[it.key] = true
	}
	got := map[string]bool{}
	for _, k := range requested {
		if !keyRe.MatchString(k) {
			return refuse("requested key %q is not a Bitwarden name of the form <namespace>.<secret>.<key>", k)
		}
		if got[k] {
			return refuse("key %s is requested twice", k)
		}
		got[k] = true
	}
	var missing, extra []string
	for k := range want {
		if !got[k] {
			missing = append(missing, k)
		}
	}
	for k := range got {
		if !want[k] {
			extra = append(extra, k)
		}
	}
	if len(missing) > 0 || len(extra) > 0 {
		slices.Sort(missing)
		slices.Sort(extra)
		return refuse("the requested keys must be exactly the keys this branch adds to the file; not requested: %v; not added by the branch: %v", missing, extra)
	}
	return nil
}

// locationReasons are why a key cannot be own because of where the file is
// or what else the branch changes. A key is own only for apps/<ns>/<file>
// in namespace <ns>, on a branch that changes nothing outside apps/<ns>/
// that could change how the file deploys.
func locationReasons(p, ns string, f Files) []string {
	dir := appDir(p)
	if dir == "" || dir != "apps/"+ns+"/" {
		return []string{fmt.Sprintf("outside apps/%s/", ns)}
	}
	if len(f.Changed) > maxChanged {
		return []string{fmt.Sprintf("the branch changes %d files, more than the %d the check reads", len(f.Changed), maxChanged)}
	}
	var out []string
	for _, c := range f.Changed {
		for _, cp := range []string{c.Path, c.PreviousPath} {
			if cp != "" && !strings.HasPrefix(cp, dir) {
				out = append(out, "the branch also changes "+strconv.QuoteToASCII(cp))
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, c := range f.Changed {
		if c.Status == "removed" {
			continue
		}
		if slices.Contains(kustomizationNames, path.Base(c.Path)) && path.Dir(c.Path)+"/" != dir {
			out = append(out, "the branch also changes "+strconv.QuoteToASCII(c.Path)+", a nested kustomization")
			continue
		}
		b, ok := f.ChangedContent[c.Path]
		switch {
		case !ok:
			out = append(out, "the branch also changes "+strconv.QuoteToASCII(c.Path)+", which was not read")
		case bytes.Contains(b, []byte("fluxcd.io")):
			out = append(out, "the branch also changes "+strconv.QuoteToASCII(c.Path)+", which mentions fluxcd.io")
		}
	}
	return out
}

// mainReasons scans the files under apps/<ns>/ on the default branch. It
// returns, for each added key, the files that already use it, and the
// reasons every key needs approval: files that could not be scanned, and
// ExternalSecrets there that read keys without naming them.
func mainReasons(ns string, added []item, f Files) (inUse map[string][]string, reasons []string) {
	if !f.MainScanned {
		return nil, []string{fmt.Sprintf("apps/%s/ on main was not checked for keys already in use", ns)}
	}
	if n := len(f.Unread); n > 0 {
		reasons = append(reasons, fmt.Sprintf("%d files in apps/%s/ on main could not be checked for keys already in use", n, ns))
	}
	paths := make([]string, 0, len(f.MainFiles))
	for mp := range f.MainFiles {
		paths = append(paths, mp)
	}
	slices.Sort(paths)
	inUse = map[string][]string{}
	for _, mp := range paths {
		b := f.MainFiles[mp]
		lower := bytes.ToLower(b)
		for _, it := range added {
			if containsToken(lower, []byte(strings.ToLower(it.key))) && !slices.Contains(inUse[it.key], mp) {
				inUse[it.key] = append(inUse[it.key], mp)
			}
		}
		if bytes.Contains(b, []byte("external-secrets.io")) && !namesAllKeys(mp, b) {
			reasons = append(reasons, strconv.QuoteToASCII(mp)+" on main reads keys the check cannot see")
		}
	}
	return inUse, reasons
}

// isKeyByte reports whether c can be part of a Bitwarden name.
func isKeyByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-'
}

// containsToken reports whether key occurs in b with no key character
// either side of it, so demo.app.TOKEN does not match demo.app.TOKEN_2.
func containsToken(b, key []byte) bool {
	for i := 0; ; {
		j := bytes.Index(b[i:], key)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(key)
		if (start == 0 || !isKeyByte(b[start-1])) && (end == len(b) || !isKeyByte(b[end])) {
			return true
		}
		i = start + 1
	}
}

// namesAllKeys reports whether every external-secrets.io document in a
// file on the default branch passes the check's parse, so each key it reads
// is named in it. Other documents are ignored.
func namesAllKeys(p string, b []byte) bool {
	docs, err := documents(p, b)
	if err != nil {
		return false
	}
	for i, d := range docs {
		api, _ := str(d["apiVersion"])
		if !strings.HasPrefix(api, "external-secrets.io/") {
			continue
		}
		if _, err := parseExternalSecret(p, i, d); err != nil {
			return false
		}
	}
	return true
}
