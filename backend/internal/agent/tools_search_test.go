package agent

import (
	"context"
	"encoding/json"
	"testing"
)

type fakeSearchAPI struct {
	index string
	query map[string]any
}

func (f *fakeSearchAPI) Search(_ context.Context, index string, query map[string]any) (string, error) {
	f.index, f.query = index, query
	return `{"hits":{"hits":[]}}`, nil
}

func TestSearchTelemetryBuildsBoundedReadQuery(t *testing.T) {
	search := &fakeSearchAPI{}
	tools := &AWSTools{search: search}
	result, err := tools.searchTelemetry(context.Background(), json.RawMessage(`{"pattern":"frontend_error","minutes":120}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if search.index != "telemetry-*" || search.query["size"] != 30 {
		t.Fatalf("unexpected query target: %s %+v", search.index, search.query)
	}
	if result == "" {
		t.Fatal("expected OpenSearch response")
	}
}
