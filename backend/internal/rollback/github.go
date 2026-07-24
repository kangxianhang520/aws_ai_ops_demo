package rollback

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

type GitHubDispatcher struct {
	repo       string
	token      string
	workflow   string
	baseURL    string
	httpClient *http.Client
}

func NewGitHubDispatcher(repo, token, workflow string) *GitHubDispatcher {
	if workflow == "" {
		workflow = "rollback.yml"
	}
	return &GitHubDispatcher{repo: repo, token: token, workflow: workflow, baseURL: "https://api.github.com", httpClient: &http.Client{Timeout: 10 * time.Second}}
}

func (d *GitHubDispatcher) Configured() bool { return d.repo != "" && d.token != "" }

func (d *GitHubDispatcher) DispatchRollback(ctx context.Context, request Request) error {
	payload, err := json.Marshal(map[string]any{
		"ref": "main",
		"inputs": map[string]string{
			"target_sha": request.TargetSHA, "environment": request.Environment,
			"alarm_name": request.AlarmName, "request_id": request.ID,
		},
	})
	if err != nil {
		return err
	}
	path := fmt.Sprintf("/repos/%s/actions/workflows/%s/dispatches", d.repo, d.workflow)
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, d.baseURL+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	httpRequest.Header.Set("Authorization", "Bearer "+d.token)
	httpRequest.Header.Set("Accept", "application/vnd.github+json")
	httpRequest.Header.Set("Content-Type", "application/json")
	response, err := d.httpClient.Do(httpRequest)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusNoContent {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 2_000))
		return fmt.Errorf("GitHub workflow dispatch returned %d: %s", response.StatusCode, string(body))
	}
	return nil
}
