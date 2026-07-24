package searchconfig

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/yingcai/aws-ai-ops-demo/backend/internal/searchstore"
)

type request struct {
	method string
	path   string
	value  any
}

type fakeStore struct {
	policy   []byte
	getErr   error
	requests []request
}

func (f *fakeStore) GetJSON(_ context.Context, path string) ([]byte, error) {
	f.requests = append(f.requests, request{method: "GET", path: path})
	return f.policy, f.getErr
}
func (f *fakeStore) PutJSON(_ context.Context, path string, value any) ([]byte, error) {
	f.requests = append(f.requests, request{method: "PUT", path: path, value: value})
	return []byte(`{}`), nil
}
func (f *fakeStore) PostJSON(_ context.Context, path string, value any) ([]byte, error) {
	f.requests = append(f.requests, request{method: "POST", path: path, value: value})
	return []byte(`{}`), nil
}

func TestEnsureCreatesPolicyTemplateAndMigratesExistingIndexes(t *testing.T) {
	store := &fakeStore{getErr: &searchstore.HTTPError{StatusCode: 404}}
	if err := New(store).Ensure(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(store.requests) != 5 {
		t.Fatalf("got %d requests, want 5", len(store.requests))
	}
	paths := make([]string, 0, len(store.requests))
	for _, item := range store.requests {
		paths = append(paths, item.method+" "+item.path)
	}
	joined := strings.Join(paths, "\n")
	for _, expected := range []string{
		"PUT /_plugins/_ism/policies/telemetry-retention",
		"PUT /_index_template/telemetry-v1",
		"PUT /telemetry-*/_settings",
		"POST /_plugins/_ism/add/telemetry-*",
	} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing %q in requests:\n%s", expected, joined)
		}
	}
	payload, _ := json.Marshal(store.requests[1].value)
	if !strings.Contains(string(payload), `"min_index_age":"7d"`) {
		t.Fatalf("retention policy does not contain 7d: %s", payload)
	}
}

func TestEnsureUpdatesPolicyWithConcurrencyVersion(t *testing.T) {
	store := &fakeStore{policy: []byte(`{"_seq_no":7,"_primary_term":2}`)}
	if err := New(store).Ensure(context.Background()); err != nil {
		t.Fatal(err)
	}
	path := store.requests[1].path
	if path != "/_plugins/_ism/policies/telemetry-retention?if_primary_term=2&if_seq_no=7" {
		t.Fatalf("unexpected update path %q", path)
	}
}

func TestHTTPStatusHelperOnlyMatchesTypedError(t *testing.T) {
	if searchstore.IsHTTPStatus(errors.New("404"), 404) {
		t.Fatal("plain text error must not be treated as an HTTP status")
	}
}
