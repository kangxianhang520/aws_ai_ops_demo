package logcleaner

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/searchstore"
)

type ObjectStore interface {
	GetObject(context.Context, *s3.GetObjectInput, ...func(*s3.Options)) (*s3.GetObjectOutput, error)
}

type SearchStore interface {
	Bulk(context.Context, []searchstore.Document) error
}

type Processor struct {
	objects   ObjectStore
	search    SearchStore
	now       func() time.Time
	batchSize int
}

type telemetryBatch struct {
	SchemaVersion int              `json:"schemaVersion"`
	Events        []TelemetryEvent `json:"events"`
}

type TelemetryEvent struct {
	RequestID  string         `json:"requestId"`
	SessionID  string         `json:"sessionId"`
	Type       string         `json:"type"`
	OccurredAt string         `json:"occurredAt"`
	Page       string         `json:"page"`
	Attributes map[string]any `json:"attributes"`
}

type indexedEvent struct {
	TelemetryEvent
	IngestedAt   string `json:"ingestedAt"`
	SourceBucket string `json:"sourceBucket"`
	SourceKey    string `json:"sourceKey"`
}

func New(objects ObjectStore, search SearchStore) *Processor {
	return &Processor{objects: objects, search: search, now: time.Now, batchSize: 500}
}

// Process downloads one telemetry GZIP object. A JSON decoder accepts newline-delimited
// batches and the former Firehose concatenated format, then bulk-indexes stable requestIds.
func (p *Processor) Process(ctx context.Context, bucket, key string) (int, error) {
	if bucket == "" || key == "" {
		return 0, fmt.Errorf("source bucket and key are required")
	}
	object, err := p.objects.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)})
	if err != nil {
		return 0, fmt.Errorf("download s3://%s/%s: %w", bucket, key, err)
	}
	defer func() { _ = object.Body.Close() }()
	reader, err := gzip.NewReader(object.Body)
	if err != nil {
		return 0, fmt.Errorf("open gzip s3://%s/%s: %w", bucket, key, err)
	}
	defer func() { _ = reader.Close() }()

	decoder := json.NewDecoder(reader)
	documents := make([]searchstore.Document, 0, p.batchSize)
	total := 0
	for {
		var batch telemetryBatch
		if err := decoder.Decode(&batch); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return total, fmt.Errorf("decode telemetry object %s: %w", key, err)
		}
		if batch.SchemaVersion != 1 {
			return total, fmt.Errorf("unsupported telemetry schema version %d in %s", batch.SchemaVersion, key)
		}
		for _, event := range batch.Events {
			if event.RequestID == "" || event.Type == "" || event.OccurredAt == "" {
				return total, fmt.Errorf("telemetry event in %s is missing requestId, type, or occurredAt", key)
			}
			occurred, parseErr := time.Parse(time.RFC3339Nano, event.OccurredAt)
			if parseErr != nil {
				return total, fmt.Errorf("event %s has invalid occurredAt: %w", event.RequestID, parseErr)
			}
			documents = append(documents, searchstore.Document{
				Index: "telemetry-" + occurred.UTC().Format("2006.01.02"), ID: event.RequestID,
				Source: indexedEvent{TelemetryEvent: event, IngestedAt: p.now().UTC().Format(time.RFC3339Nano), SourceBucket: bucket, SourceKey: key},
			})
			if len(documents) >= p.batchSize {
				if err := p.search.Bulk(ctx, documents); err != nil {
					return total, fmt.Errorf("index telemetry from %s: %w", key, err)
				}
				total += len(documents)
				documents = documents[:0]
			}
		}
	}
	if len(documents) > 0 {
		if err := p.search.Bulk(ctx, documents); err != nil {
			return total, fmt.Errorf("index telemetry from %s: %w", key, err)
		}
		total += len(documents)
	}
	return total, nil
}
