package telemetrywriter

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type ObjectStore interface {
	PutObject(context.Context, *s3.PutObjectInput, ...func(*s3.Options)) (*s3.PutObjectOutput, error)
}

type Writer struct {
	objects ObjectStore
	bucket  string
	now     func() time.Time
}

type telemetryBatch struct {
	SchemaVersion int               `json:"schemaVersion"`
	Events        []json.RawMessage `json:"events"`
}

func New(objects ObjectStore, bucket string) *Writer {
	return &Writer{objects: objects, bucket: bucket, now: time.Now}
}

// Handle validates an SQS batch and stores it as one GZIP NDJSON object. Returning
// an error retries the complete batch; after maxReceiveCount SQS moves it to the DLQ.
func (w *Writer) Handle(ctx context.Context, event events.SQSEvent) error {
	if w.bucket == "" {
		return fmt.Errorf("raw log bucket is required")
	}
	if len(event.Records) == 0 {
		return nil
	}

	var compressed bytes.Buffer
	gzipWriter := gzip.NewWriter(&compressed)
	for _, record := range event.Records {
		var batch telemetryBatch
		if err := json.Unmarshal([]byte(record.Body), &batch); err != nil {
			_ = gzipWriter.Close()
			return fmt.Errorf("decode SQS message %s: %w", record.MessageId, err)
		}
		if batch.SchemaVersion != 1 || len(batch.Events) == 0 {
			_ = gzipWriter.Close()
			return fmt.Errorf("SQS message %s has invalid telemetry batch", record.MessageId)
		}
		if _, err := io.WriteString(gzipWriter, record.Body+"\n"); err != nil {
			_ = gzipWriter.Close()
			return fmt.Errorf("compress telemetry batch: %w", err)
		}
	}
	if err := gzipWriter.Close(); err != nil {
		return fmt.Errorf("finish telemetry compression: %w", err)
	}

	now := w.now().UTC()
	key := fmt.Sprintf(
		"raw/year=%04d/month=%02d/day=%02d/hour=%02d/batch-%d.json.gz",
		now.Year(), now.Month(), now.Day(), now.Hour(), now.UnixNano(),
	)
	_, err := w.objects.PutObject(ctx, &s3.PutObjectInput{
		Bucket:          aws.String(w.bucket),
		Key:             aws.String(key),
		Body:            bytes.NewReader(compressed.Bytes()),
		ContentEncoding: aws.String("gzip"),
		ContentType:     aws.String("application/x-ndjson"),
	})
	if err != nil {
		return fmt.Errorf("write telemetry batch to s3://%s/%s: %w", w.bucket, key, err)
	}
	return nil
}
