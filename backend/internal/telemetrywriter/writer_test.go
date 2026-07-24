package telemetrywriter

import (
	"compress/gzip"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type fakeStore struct {
	input *s3.PutObjectInput
	body  string
}

func (f *fakeStore) PutObject(_ context.Context, input *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	f.input = input
	reader, err := gzip.NewReader(input.Body)
	if err != nil {
		return nil, err
	}
	decompressed, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	f.body = string(decompressed)
	return &s3.PutObjectOutput{}, nil
}

func TestHandleWritesOnePartitionedGzipObject(t *testing.T) {
	store := &fakeStore{}
	writer := New(store, "raw-bucket")
	writer.now = func() time.Time { return time.Date(2026, 7, 23, 11, 12, 13, 99, time.UTC) }
	one := `{"schemaVersion":1,"events":[{"requestId":"r1"}]}`
	two := `{"schemaVersion":1,"events":[{"requestId":"r2"}]}`

	err := writer.Handle(context.Background(), events.SQSEvent{Records: []events.SQSMessage{
		{MessageId: "m1", Body: one}, {MessageId: "m2", Body: two},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if got := *store.input.Key; !strings.HasPrefix(got, "raw/year=2026/month=07/day=23/hour=11/batch-") {
		t.Fatalf("unexpected key %q", got)
	}
	if store.body != one+"\n"+two+"\n" {
		t.Fatalf("unexpected body %q", store.body)
	}
}

func TestHandleRejectsInvalidBatch(t *testing.T) {
	writer := New(&fakeStore{}, "raw-bucket")
	err := writer.Handle(context.Background(), events.SQSEvent{Records: []events.SQSMessage{{MessageId: "bad", Body: `{"events":[]}`}}})
	if err == nil {
		t.Fatal("expected invalid telemetry batch to fail for SQS retry")
	}
}
