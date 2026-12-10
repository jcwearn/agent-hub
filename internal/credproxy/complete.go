package credproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// claudeCodeSystem opens every system prompt: the API accepts a Claude Code
// OAuth token only for requests that say they come from Claude Code.
const claudeCodeSystem = "You are Claude Code, Anthropic's official CLI for Claude."

// Complete sends one user message to model with the controller's own token
// and returns the text of the reply. It is for the controller's small jobs,
// such as naming a thread, not for sessions, which go through ServeHTTP.
func (p *Proxy) Complete(ctx context.Context, model, system, prompt string, maxTokens int) (string, error) {
	token, err := p.currentToken()
	if err != nil {
		return "", err
	}
	type text struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	body, err := json.Marshal(map[string]any{
		"model":      model,
		"max_tokens": maxTokens,
		"system":     []text{{"text", claudeCodeSystem}, {"text", system}},
		"messages":   []map[string]string{{"role": "user", "content": prompt}},
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cfg.Upstream.JoinPath("v1", "messages").String(), bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Anthropic-Version", "2023-06-01")
	req.Header.Set("Anthropic-Beta", oauthBeta)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", fmt.Errorf("messages API: %s: %s", resp.Status, bytes.TrimSpace(b))
	}
	var out struct {
		Content []text `json:"content"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return "", fmt.Errorf("messages API: %w", err)
	}
	for _, c := range out.Content {
		if c.Type == "text" {
			return c.Text, nil
		}
	}
	return "", errors.New("messages API: the reply has no text")
}
