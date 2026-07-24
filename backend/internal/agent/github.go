package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// Issue 是已创建的 GitHub 工单。
type Issue struct {
	Number int    `json:"number"`
	URL    string `json:"html_url"`
}

// GitHubClient 只做两件事：立案开单、销案关单。未配置 token/repo 时降级为不动作。
type GitHubClient struct {
	repo       string
	token      string
	baseURL    string
	httpClient *http.Client
}

func NewGitHubClient(repo, token string) *GitHubClient {
	return &GitHubClient{repo: repo, token: token, baseURL: "https://api.github.com", httpClient: &http.Client{Timeout: 10 * time.Second}}
}

func (c *GitHubClient) Configured() bool {
	return c.repo != "" && c.token != ""
}

func (c *GitHubClient) CreateIssue(ctx context.Context, title, body string, labels []string) (Issue, error) {
	var issue Issue
	payload := map[string]any{"title": title, "body": body}
	if len(labels) > 0 {
		payload["labels"] = labels
	}
	err := c.call(ctx, http.MethodPost, fmt.Sprintf("/repos/%s/issues", c.repo), payload, &issue)
	if err != nil {
		return Issue{}, fmt.Errorf("create issue: %w", err)
	}
	return issue, nil
}

func (c *GitHubClient) CloseIssue(ctx context.Context, number int, comment string) error {
	if comment != "" {
		if err := c.call(ctx, http.MethodPost, fmt.Sprintf("/repos/%s/issues/%d/comments", c.repo, number), map[string]any{"body": comment}, nil); err != nil {
			return fmt.Errorf("comment issue #%d: %w", number, err)
		}
	}
	if err := c.call(ctx, http.MethodPatch, fmt.Sprintf("/repos/%s/issues/%d", c.repo, number), map[string]any{"state": "closed", "state_reason": "completed"}, nil); err != nil {
		return fmt.Errorf("close issue #%d: %w", number, err)
	}
	return nil
}

func (c *GitHubClient) call(ctx context.Context, method, path string, payload any, result any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+c.token)
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("Content-Type", "application/json")
	response, err := c.httpClient.Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return fmt.Errorf("github %s %s returned %d", method, path, response.StatusCode)
	}
	if result != nil {
		return json.NewDecoder(response.Body).Decode(result)
	}
	return nil
}
