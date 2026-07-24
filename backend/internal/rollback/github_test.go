package rollback

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGitHubDispatcherUsesWorkflowDispatch(t *testing.T) {
	var payload struct {
		Ref    string            `json:"ref"`
		Inputs map[string]string `json:"inputs"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.Path != "/repos/o/r/actions/workflows/rollback.yml/dispatches" {
			t.Fatalf("unexpected request %s %s", request.Method, request.URL.Path)
		}
		if request.Header.Get("Authorization") != "Bearer token" {
			t.Fatal("missing bearer token")
		}
		_ = json.NewDecoder(request.Body).Decode(&payload)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	dispatcher := NewGitHubDispatcher("o/r", "token", "rollback.yml")
	dispatcher.baseURL = server.URL
	err := dispatcher.DispatchRollback(context.Background(), Request{
		ID: "request-1", TargetSHA: "0123456789abcdef0123456789abcdef01234567", Environment: "dev", AlarmName: "api-5xx",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if payload.Ref != "main" || payload.Inputs["request_id"] != "request-1" || payload.Inputs["target_sha"] == "" {
		t.Fatalf("unexpected dispatch payload: %+v", payload)
	}
}
