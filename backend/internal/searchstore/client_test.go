package searchstore

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
)

func TestBulkBuildsSignedNDJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.Path != "/_bulk" {
			t.Fatalf("unexpected request %s %s", request.Method, request.URL.Path)
		}
		if request.Header.Get("Authorization") == "" {
			t.Fatal("expected SigV4 authorization header")
		}
		body, _ := io.ReadAll(request.Body)
		text := string(body)
		if !strings.Contains(text, `"_index":"telemetry-2026.07.23"`) || !strings.Contains(text, `"_id":"request-1"`) {
			t.Fatalf("unexpected bulk payload: %s", text)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"errors":false}`))
	}))
	defer server.Close()

	client := New(server.URL, "us-west-2", aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
		return aws.Credentials{AccessKeyID: "test", SecretAccessKey: "secret"}, nil
	}))
	err := client.Bulk(context.Background(), []Document{{
		Index: "telemetry-2026.07.23", ID: "request-1", Source: map[string]any{"type": "game_started"},
	}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSearchAllowsAnEmptyIndexPattern(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Path != "/telemetry-*/_search" {
			t.Fatalf("unexpected request %s %s", request.Method, request.URL.Path)
		}
		if request.URL.Query().Get("ignore_unavailable") != "true" || request.URL.Query().Get("allow_no_indices") != "true" {
			t.Fatalf("missing safe empty-index options: %s", request.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`{"hits":{"total":{"value":0}},"aggregations":{}}`))
	}))
	defer server.Close()

	client := New(server.URL, "us-west-2", aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
		return aws.Credentials{AccessKeyID: "test", SecretAccessKey: "secret"}, nil
	}))
	if _, err := client.Search(context.Background(), "telemetry-*", map[string]any{"size": 0}); err != nil {
		t.Fatalf("unexpected search error: %v", err)
	}
}
