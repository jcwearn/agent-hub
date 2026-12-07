// Package github is the controller's side of the agent-hub GitHub App: it
// signs as the App, mints short-lived installation tokens narrowed per use,
// and keeps the list of repos the App is installed on. Only the controller
// holds the App's private key; session pods never see it or any token minted
// with it.
package github

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Config identifies the App and where its key is mounted.
type Config struct {
	AppID   string
	KeyFile string
	// BaseURL is https://api.github.com unless testing.
	BaseURL string
	HTTP    *http.Client
	Now     func() time.Time
}

// App signs requests as the GitHub App and its single installation.
type App struct {
	cfg Config

	keyMu   sync.Mutex
	key     *rsa.PrivateKey
	modTime time.Time

	instMu       sync.Mutex
	installation int64
	owner        string
}

// New reads the private key, and fails if it cannot.
func New(cfg Config) (*App, error) {
	if cfg.AppID == "" || cfg.KeyFile == "" {
		return nil, errors.New("github: an App ID and a key file are required")
	}
	a := &App{cfg: cfg}
	if _, err := a.currentKey(); err != nil {
		return nil, err
	}
	return a, nil
}

// ParsePrivateKey reads the PEM key GitHub hands out (PKCS#1, or PKCS#8 if
// it was converted).
func ParsePrivateKey(pemBytes []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, errors.New("no PEM block in private key")
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse private key: %w", err)
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("private key is not RSA")
	}
	return rk, nil
}

// currentKey returns the key, parsing the file again if it has changed since
// the last read, so a rotated key (an ESO force-sync) needs no restart. While
// the file is briefly unreadable, as when the kubelet swaps a Secret's files,
// the last good key is used.
func (a *App) currentKey() (*rsa.PrivateKey, error) {
	a.keyMu.Lock()
	defer a.keyMu.Unlock()
	fi, err := os.Stat(a.cfg.KeyFile)
	if err != nil {
		return a.fallbackKey(fmt.Errorf("GitHub App key: %w", err))
	}
	if a.key != nil && fi.ModTime().Equal(a.modTime) {
		return a.key, nil
	}
	b, err := os.ReadFile(a.cfg.KeyFile)
	if err != nil {
		return a.fallbackKey(fmt.Errorf("GitHub App key: %w", err))
	}
	k, err := ParsePrivateKey(b)
	if err != nil {
		return a.fallbackKey(fmt.Errorf("GitHub App key: %w", err))
	}
	if a.key != nil {
		slog.Info("GitHub App key reloaded")
	}
	a.key, a.modTime = k, fi.ModTime()
	return k, nil
}

func (a *App) fallbackKey(err error) (*rsa.PrivateKey, error) {
	if a.key == nil {
		return nil, err
	}
	slog.Warn("using the last GitHub App key read", "err", err)
	return a.key, nil
}

// jwt returns the App-level token used to find the installation and to ask
// for installation tokens. iat is backdated a minute for clock skew; GitHub
// caps exp at ten minutes.
func (a *App) jwt() (string, error) {
	key, err := a.currentKey()
	if err != nil {
		return "", err
	}
	now := a.now()
	enc := base64.RawURLEncoding
	header := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, err := json.Marshal(map[string]any{
		"iat": now.Add(-time.Minute).Unix(),
		"exp": now.Add(9 * time.Minute).Unix(),
		"iss": a.cfg.AppID,
	})
	if err != nil {
		return "", err
	}
	signingInput := header + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signingInput + "." + enc.EncodeToString(sig), nil
}

// Installation returns the App's installation id and the account it is
// installed on, asking GitHub the first time. The App is meant to have
// exactly one installation; anything else is an error rather than a guess.
func (a *App) Installation(ctx context.Context) (id int64, owner string, err error) {
	a.instMu.Lock()
	defer a.instMu.Unlock()
	if a.installation != 0 {
		return a.installation, a.owner, nil
	}
	jwt, err := a.jwt()
	if err != nil {
		return 0, "", err
	}
	var insts []struct {
		ID      int64 `json:"id"`
		Account struct {
			Login string `json:"login"`
		} `json:"account"`
	}
	if err := a.do(ctx, jwt, http.MethodGet, "/app/installations", nil, http.StatusOK, &insts); err != nil {
		return 0, "", err
	}
	if len(insts) != 1 {
		return 0, "", fmt.Errorf("github: the App has %d installations; it needs exactly one", len(insts))
	}
	a.installation, a.owner = insts[0].ID, insts[0].Account.Login
	return a.installation, a.owner, nil
}

// Token is an installation access token.
type Token struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

// InstallationToken mints a token limited to repos (names without the
// owner) and permissions. Both are required: an empty list would mean
// "everything the installation has".
func (a *App) InstallationToken(ctx context.Context, repos []string, permissions map[string]string) (Token, error) {
	if len(repos) == 0 || len(permissions) == 0 {
		return Token{}, errors.New("installation token must name repositories and permissions")
	}
	return a.mint(ctx, repos, permissions)
}

// mint is InstallationToken without the repo requirement; the registry uses
// it, with metadata:read alone, to list every repo the App is installed on.
func (a *App) mint(ctx context.Context, repos []string, permissions map[string]string) (Token, error) {
	id, _, err := a.Installation(ctx)
	if err != nil {
		return Token{}, err
	}
	jwt, err := a.jwt()
	if err != nil {
		return Token{}, err
	}
	body := map[string]any{"permissions": permissions}
	if len(repos) > 0 {
		body["repositories"] = repos
	}
	var t Token
	path := "/app/installations/" + strconv.FormatInt(id, 10) + "/access_tokens"
	if err := a.do(ctx, jwt, http.MethodPost, path, body, http.StatusCreated, &t); err != nil {
		return Token{}, fmt.Errorf("installation token: %w", err)
	}
	if t.Token == "" {
		return Token{}, errors.New("installation token: empty token in response")
	}
	return t, nil
}

// do calls the GitHub API with a bearer credential (the App JWT or an
// installation token) and decodes the answer into out.
func (a *App) do(ctx context.Context, bearer, method, path string, in any, want int, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.baseURL()+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.client().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != want {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return &StatusError{Method: method, Path: strings.SplitN(path, "?", 2)[0], Code: resp.StatusCode, Message: strings.TrimSpace(string(msg))}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// StatusError is a GitHub answer with an unexpected status.
type StatusError struct {
	Method, Path string
	Code         int
	Message      string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("%s %s: GitHub answered %d: %s", e.Method, e.Path, e.Code, e.Message)
}

func (a *App) now() time.Time {
	if a.cfg.Now != nil {
		return a.cfg.Now()
	}
	return time.Now()
}

func (a *App) baseURL() string {
	if a.cfg.BaseURL != "" {
		return a.cfg.BaseURL
	}
	return "https://api.github.com"
}

func (a *App) client() *http.Client {
	if a.cfg.HTTP != nil {
		return a.cfg.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}
