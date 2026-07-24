package main

import (
	"context"
	"os"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/telemetrywriter"
)

func main() {
	cfg, err := config.LoadDefaultConfig(context.Background())
	if err != nil {
		panic(err)
	}
	writer := telemetrywriter.New(s3.NewFromConfig(cfg), os.Getenv("RAW_LOG_BUCKET"))
	lambda.Start(func(ctx context.Context, event events.SQSEvent) error {
		return writer.Handle(ctx, event)
	})
}
