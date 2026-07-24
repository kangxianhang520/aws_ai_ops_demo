package logcleaner

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/searchstore"
)

type fakeObjects struct{ body []byte }

func (f fakeObjects) GetObject(_ context.Context, _ *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	return &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(f.body))}, nil
}

type fakeSearch struct{ documents []searchstore.Document }

func (f *fakeSearch) Bulk(_ context.Context, documents []searchstore.Document) error {
	f.documents = append(f.documents, documents...)
	return nil
}

func TestProcessConcatenatedTelemetryRecords(t *testing.T) {
	raw := `{"schemaVersion":1,"events":[{"requestId":"r1","sessionId":"s1","type":"game_started","occurredAt":"2026-07-23T01:02:03Z","page":"/","attributes":{}}]}` +
		`{"schemaVersion":1,"events":[{"requestId":"r2","sessionId":"s1","type":"frontend_error","occurredAt":"2026-07-24T01:02:03Z","page":"/","attributes":{"message":"boom"}}]}`
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	_, _ = writer.Write([]byte(raw))
	_ = writer.Close()

	search := &fakeSearch{}
	processor := New(fakeObjects{body: compressed.Bytes()}, search)
	processor.now = func() time.Time { return time.Date(2026, 7, 25, 0, 0, 0, 0, time.UTC) }
	count, err := processor.Process(context.Background(), "raw-bucket", "raw/file.gz")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if count != 2 || len(search.documents) != 2 {
		t.Fatalf("expected two indexed events, count=%d docs=%d", count, len(search.documents))
	}
	if search.documents[0].Index != "telemetry-2026.07.23" || search.documents[1].ID != "r2" {
		t.Fatalf("unexpected documents: %+v", search.documents)
	}
}
