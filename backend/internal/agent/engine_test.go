package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestOpenAICompatibleEngineCompletion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Fatalf("authorization = %q", got)
		}
		var request chatCompletionRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if request.Model != "deepseek-v4-flash" || len(request.Messages) != 2 {
			t.Fatalf("unexpected request: %+v", request)
		}
		if request.Messages[0].Role != "system" || request.Messages[0].Content != "system prompt" {
			t.Fatalf("system message = %+v", request.Messages[0])
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"诊断完成"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()

	engine := NewOpenAICompatibleEngine(server.Client(), server.URL, "test-key", "deepseek-v4-flash", nil)
	result, err := engine.Investigate(context.Background(), "system prompt", "alarm")
	if err != nil {
		t.Fatal(err)
	}
	if result != "诊断完成" {
		t.Fatalf("result = %q", result)
	}
}

func TestOpenAICompatibleEngineToolLoop(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request chatCompletionRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		if calls.Add(1) == 1 {
			if len(request.Tools) != 1 || request.Tools[0].Function.Name != "get_status" {
				t.Fatalf("tools = %+v", request.Tools)
			}
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"call-1","type":"function","function":{"name":"get_status","arguments":"{\"service\":\"api\"}"}}]},"finish_reason":"tool_calls"}]}`))
			return
		}
		if len(request.Messages) != 4 {
			t.Fatalf("messages = %+v", request.Messages)
		}
		toolResult := request.Messages[3]
		if toolResult.Role != "tool" || toolResult.ToolCallID != "call-1" || toolResult.Content != "api is healthy" {
			t.Fatalf("tool result = %+v", toolResult)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"服务正常"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()

	tool := Tool{
		Name: "get_status", Description: "read service status",
		Schema: map[string]any{"type": "object"},
		Run: func(_ context.Context, input json.RawMessage) (string, error) {
			if !strings.Contains(string(input), `"service":"api"`) {
				t.Fatalf("input = %s", input)
			}
			return "api is healthy", nil
		},
	}
	engine := NewOpenAICompatibleEngine(server.Client(), server.URL+"/", "test-key", "model", []Tool{tool})
	result, err := engine.Investigate(context.Background(), "system", "alarm")
	if err != nil {
		t.Fatal(err)
	}
	if result != "服务正常" || calls.Load() != 2 {
		t.Fatalf("result=%q calls=%d", result, calls.Load())
	}
}

func TestOpenAICompatibleEngineRequiresAPIKey(t *testing.T) {
	engine := NewOpenAICompatibleEngine(nil, "https://example.com/v1", "", "model", nil)
	_, err := engine.Investigate(context.Background(), "system", "prompt")
	if err == nil || !strings.Contains(err.Error(), "API key") {
		t.Fatalf("err = %v", err)
	}
}

func TestOpenAICompatibleEngineReportsAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = w.Write([]byte(`{"error":{"message":"insufficient balance","type":"billing_error"}}`))
	}))
	defer server.Close()
	engine := NewOpenAICompatibleEngine(server.Client(), server.URL, "test-key", "model", nil)
	_, err := engine.Investigate(context.Background(), "system", "prompt")
	if err == nil || !strings.Contains(err.Error(), "http=402") || !strings.Contains(err.Error(), "insufficient balance") {
		t.Fatalf("err = %v", err)
	}
}
