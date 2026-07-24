package analytics

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-lambda-go/events"
)

type fakeSearch struct {
	response string
	query    map[string]any
}

func (f *fakeSearch) Search(_ context.Context, index string, query map[string]any) (string, error) {
	if index != "telemetry-*" {
		panic("unexpected index " + index)
	}
	f.query = query
	return f.response, nil
}

func TestSummary(t *testing.T) {
	search := &fakeSearch{response: `{"hits":{"total":{"value":42}},"aggregations":{"unique_sessions":{"value":7},"error_events":{"doc_count":2},"event_types":{"buckets":[{"key":"game_started","doc_count":9}]},"timeline":{"buckets":[{"key_as_string":"2026-07-24T00:00:00.000Z","doc_count":5,"errors":{"doc_count":1}}]},"api_performance":{"average_duration":{"value":123.4}},"web_vitals":{"metrics":{"buckets":[{"key":"LCP","doc_count":3,"average_scaled":{"value":1800500}},{"key":"CLS","doc_count":2,"average_scaled":{"value":60000}}]}}}}`}
	handler := NewHandler(search, "*")
	handler.now = func() time.Time { return time.Date(2026, 7, 24, 1, 0, 0, 0, time.UTC) }
	response, err := handler.Handle(context.Background(), events.APIGatewayProxyRequest{HTTPMethod: "GET", QueryStringParameters: map[string]string{"hours": "24"}})
	if err != nil || response.StatusCode != 200 {
		t.Fatalf("expected 200, got %d, err=%v", response.StatusCode, err)
	}
	for _, expected := range []string{`"totalEvents":42`, `"uniqueSessions":7`, `"errorEvents":2`, `"averageApiDurationMs":123.4`, `"name":"LCP","average":1800.5`, `"name":"CLS","average":0.06`} {
		if !strings.Contains(response.Body, expected) {
			t.Fatalf("expected %s in %s", expected, response.Body)
		}
	}
	if search.query["size"] != 0 {
		t.Fatal("analytics query must not return raw documents")
	}
}

func TestRejectsInvalidWindow(t *testing.T) {
	handler := NewHandler(&fakeSearch{}, "*")
	response, err := handler.Handle(context.Background(), events.APIGatewayProxyRequest{HTTPMethod: "GET", QueryStringParameters: map[string]string{"hours": "1000"}})
	if err != nil || response.StatusCode != 400 {
		t.Fatalf("expected 400, got %d, err=%v", response.StatusCode, err)
	}
}
