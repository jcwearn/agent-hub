package ghproxy

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jcwearn/agent-hub/internal/github"
	"github.com/jcwearn/agent-hub/internal/store"
)

// repoPart is an owner or repo name as it may appear in a git URL.
var repoPart = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// git serves git smart-HTTP: ref advertisements and fetches are checked like
// reads; pushes have every ref command decided before a byte reaches GitHub.
func (p *Proxy) git(w http.ResponseWriter, r *http.Request, sess store.Session, rest string) {
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) != 3 {
		http.NotFound(w, r)
		return
	}
	owner, name, op := parts[0], strings.TrimSuffix(parts[1], ".git"), parts[2]
	if !repoPart.MatchString(owner) || !repoPart.MatchString(name) || name == "." || name == ".." || owner == "." || owner == ".." {
		http.NotFound(w, r)
		return
	}
	repo := owner + "/" + name

	switch {
	case op == "info/refs" && r.Method == http.MethodGet:
		service := r.URL.Query().Get("service")
		if service != "git-upload-pack" && service != "git-receive-pack" {
			p.gitRefuse(w, r, sess, "advertise "+repo, deny("only smart HTTP is served"))
			return
		}
		access := github.Read
		if service == "git-receive-pack" {
			access = github.Write
		}
		p.gitForward(w, r, sess, repo, op, "advertise "+repo+" "+service, access)
	case op == "git-upload-pack" && r.Method == http.MethodPost:
		p.gitForward(w, r, sess, repo, op, "fetch "+repo, github.Read)
	case op == "git-receive-pack" && r.Method == http.MethodPost:
		p.push(w, r, sess, repo)
	default:
		http.NotFound(w, r)
	}
}

// gitForward forwards a read (advertisement or fetch) once the repo passes.
func (p *Proxy) gitForward(w http.ResponseWriter, r *http.Request, sess store.Session, repo, op, target string, access github.Access) {
	d := p.policy.Fetch(repo)
	if d.Verdict != Allow {
		p.gitRefuse(w, r, sess, target, d)
		return
	}
	p.record(r.Context(), sess, "git", target, d, nil)
	p.gitUpstream(w, r, repo, op, access, r.Body, r.ContentLength)
}

// gitUpstream sends a smart-HTTP request (op is info/refs, git-upload-pack
// or git-receive-pack) to the repo on GitHub with a narrowed token.
func (p *Proxy) gitUpstream(w http.ResponseWriter, r *http.Request, repo, op string, access github.Access, body io.Reader, length int64) {
	tok, ok := p.token(r.Context(), w, []string{repo}, access)
	if !ok {
		return
	}
	u := *p.cfg.Git
	u.Path = strings.TrimSuffix(u.Path, "/") + "/" + repo + ".git/" + op
	u.RawPath = ""
	u.RawQuery = r.URL.RawQuery
	p.forward(w, r, &u, basicAuth(tok), body, length, gitHeaders)
}

func (p *Proxy) gitRefuse(w http.ResponseWriter, r *http.Request, sess store.Session, target string, d Decision) {
	p.record(r.Context(), sess, "git", target, d, nil)
	http.Error(w, refusal(d), http.StatusForbidden)
}

// push decides a receive-pack request from its command list, then forwards
// it whole, or refuses every ref with a report git prints.
func (p *Proxy) push(w http.ResponseWriter, r *http.Request, sess store.Session, repo string) {
	var body io.Reader = http.MaxBytesReader(w, r.Body, maxPushBody)
	header := r.Header
	if strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
		gz, err := gzip.NewReader(body)
		if err != nil {
			http.Error(w, "bad gzip body", http.StatusBadRequest)
			return
		}
		body = gz
		header = r.Header.Clone()
		header.Del("Content-Encoding")
	}
	br := bufio.NewReader(body)
	cmds, caps, raw, err := readCommands(br)
	if err != nil {
		p.gitRefuse(w, r, sess, "push "+repo, deny(err.Error()))
		return
	}
	// git sends a lone flush to probe credentials before a large push.
	if len(cmds) == 0 {
		if d := p.policy.Fetch(repo); d.Verdict != Allow {
			p.gitRefuse(w, r, sess, "push "+repo, d)
			return
		}
		r.Header = header
		p.gitUpstream(w, r, repo, "git-receive-pack", github.Write, io.MultiReader(bytes.NewReader(raw), br), -1)
		return
	}

	decisions := p.grantPush(r.Context(), sess, p.policy.Push(r.Context(), sess.ThreadID, repo, cmds))
	allowed := true
	for _, d := range decisions {
		u := d.Update
		p.record(r.Context(), sess, "git", "push "+repo+" "+u.Ref, d.Decision, map[string]any{"ref": u.Ref, "old": u.Old, "new": u.New})
		allowed = allowed && d.Verdict == Allow
	}
	if !allowed {
		// Read the rest, so git sees the report rather than a reset.
		_, _ = io.Copy(io.Discard, br)
		writeReport(w, caps, decisions)
		return
	}

	r.Header = header
	p.gitUpstream(unsized{w}, r, repo, "git-receive-pack", github.Write, io.MultiReader(bytes.NewReader(raw), br), -1)
	for _, d := range decisions {
		if d.Create {
			p.recordCreated(r.Context(), sess, repo, d.Update)
		}
	}
}

// unsized drops the upstream Content-Length, so the client sees the end of
// a push's response only when the handler returns, after recordCreated.
type unsized struct{ http.ResponseWriter }

func (w unsized) WriteHeader(code int) {
	w.Header().Del("Content-Length")
	w.ResponseWriter.WriteHeader(code)
}

func (w unsized) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// grantPush lets a push whose refs are allowed or need approval through if
// the thread holds a grant for every ref that needs one, using them up. A
// denied ref refuses the push whatever is granted.
func (p *Proxy) grantPush(ctx context.Context, sess store.Session, decisions []RefDecision) []RefDecision {
	var asks []store.GrantKey
	for _, d := range decisions {
		switch d.Verdict {
		case Deny:
			return decisions
		case Approve:
			if len(d.Asks) == 0 {
				return decisions
			}
			asks = append(asks, d.Asks...)
		}
	}
	if len(asks) == 0 {
		return decisions
	}
	granted := p.grant(ctx, sess, Decision{Verdict: Approve, Asks: asks})
	if granted.Verdict != Allow {
		return decisions
	}
	for i := range decisions {
		if decisions[i].Verdict == Approve {
			decisions[i].Verdict = Allow
			decisions[i].Reason = "approved: " + decisions[i].Reason
			decisions[i].ApprovedBy = granted.ApprovedBy
		}
	}
	return decisions
}

// recordCreated records an agent branch as the thread's once GitHub shows
// it at the pushed commit. A push GitHub rejected records nothing.
func (p *Proxy) recordCreated(ctx context.Context, sess store.Session, repo string, u RefUpdate) {
	ctx = context.WithoutCancel(ctx)
	for try := range p.verifyTries {
		if try > 0 {
			time.Sleep(time.Duration(try) * 200 * time.Millisecond)
		}
		sha, err := p.gh.RefSHA(ctx, repo, u.Ref)
		if err != nil {
			slog.Warn("github proxy: checking a pushed ref", "repo", repo, "ref", u.Ref, "err", err)
			continue
		}
		if sha != u.New {
			continue
		}
		if err := p.st.RecordAgentRef(ctx, repo, u.Ref, sess.ThreadID); err != nil {
			slog.Error("github proxy: recording an agent ref", "repo", repo, "ref", u.Ref, "err", err)
		}
		return
	}
	slog.Warn("github proxy: a created agent ref is not on GitHub; not recorded", "repo", repo, "ref", u.Ref, "thread", sess.ThreadID)
}

// Limits on the command list a push may send before its pack.
const (
	maxCommands  = 1000
	maxPktLen    = 65520
	maxCmdsBytes = 1 << 20
)

var oid = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// readCommands reads a receive-pack request's update commands, up to and
// including the flush that ends them, returning the commands, the
// capabilities on the first one, and the bytes read (to send on unchanged).
func readCommands(br *bufio.Reader) (cmds []RefUpdate, caps []string, raw []byte, err error) {
	var buf bytes.Buffer
	first := true
	for {
		var hdr [4]byte
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			return nil, nil, nil, errors.New("truncated push request")
		}
		buf.Write(hdr[:])
		n, err := strconv.ParseUint(string(hdr[:]), 16, 16)
		if err != nil {
			return nil, nil, nil, errors.New("malformed push request")
		}
		if n == 0 {
			return cmds, caps, buf.Bytes(), nil
		}
		if n < 5 || n > maxPktLen || buf.Len()+int(n) > maxCmdsBytes {
			return nil, nil, nil, errors.New("malformed push request")
		}
		line := make([]byte, n-4)
		if _, err := io.ReadFull(br, line); err != nil {
			return nil, nil, nil, errors.New("truncated push request")
		}
		buf.Write(line)
		text := strings.TrimSuffix(string(line), "\n")
		if first {
			first = false
			if cmd, c, ok := strings.Cut(text, "\x00"); ok {
				text, caps = cmd, strings.Fields(c)
			}
		}
		switch {
		case strings.HasPrefix(text, "shallow "):
			continue
		case strings.HasPrefix(text, "push-cert"):
			return nil, nil, nil, errors.New("signed pushes are not supported")
		}
		f := strings.Split(text, " ")
		if len(f) != 3 || !oid.MatchString(f[0]) || !oid.MatchString(f[1]) {
			return nil, nil, nil, errors.New("malformed push command")
		}
		if len(cmds) == maxCommands {
			return nil, nil, nil, fmt.Errorf("a push may update at most %d refs", maxCommands)
		}
		cmds = append(cmds, RefUpdate{Old: f[0], New: f[1], Ref: f[2]})
	}
}

// writeReport answers a refused push in receive-pack's own result format:
// every ref "ng" with its reason, so git prints "[remote rejected] ...
// (reason)". With side-band, the reasons also go to the progress channel,
// which git shows as "remote: ...".
func writeReport(w http.ResponseWriter, caps []string, decisions []RefDecision) {
	has := func(c string) bool {
		for _, x := range caps {
			if x == c {
				return true
			}
		}
		return false
	}
	var msgs []string
	for _, d := range decisions {
		if d.Verdict != Allow {
			msgs = append(msgs, d.Update.Ref+": "+refusal(d.Decision))
		}
	}
	if !has("report-status") && !has("report-status-v2") {
		http.Error(w, strings.Join(msgs, "\n"), http.StatusForbidden)
		return
	}

	var report bytes.Buffer
	writePkt(&report, "unpack ok\n")
	for _, d := range decisions {
		reason := "another ref in this push was refused"
		if d.Verdict != Allow {
			reason = refusal(d.Decision)
		}
		writePkt(&report, "ng "+d.Update.Ref+" "+oneLine(reason)+"\n")
	}
	report.WriteString("0000")

	w.Header().Set("Content-Type", "application/x-git-receive-pack-result")
	w.Header().Set("Cache-Control", "no-cache")
	var out bytes.Buffer
	band := 0
	switch {
	case has("side-band-64k"):
		band = maxPktLen - 5
	case has("side-band"):
		band = 1000 - 5
	}
	if band == 0 {
		_, _ = w.Write(report.Bytes())
		return
	}
	for _, m := range msgs {
		writePkt(&out, "\x02"+oneLine(m)+"\n")
	}
	b := report.Bytes()
	for len(b) > 0 {
		n := min(band, len(b))
		writePkt(&out, "\x01"+string(b[:n]))
		b = b[n:]
	}
	out.WriteString("0000")
	_, _ = w.Write(out.Bytes())
}

func writePkt(b *bytes.Buffer, s string) {
	fmt.Fprintf(b, "%04x%s", len(s)+4, s)
}

func oneLine(s string) string {
	s = strings.NewReplacer("\n", " ", "\r", " ", "\x00", " ").Replace(s)
	if len(s) > 900 {
		s = s[:900]
	}
	return s
}
