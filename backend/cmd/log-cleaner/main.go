package main

import (
	"context"
	"log"
	"os"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/logcleaner"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/searchstore"
)

func main() {
	ctx := context.Background()
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		log.Fatalf("load AWS config: %v", err)
	}
	endpoint := requiredEnv("OPENSEARCH_ENDPOINT")
	processor := logcleaner.New(
		s3.NewFromConfig(cfg),
		searchstore.New(endpoint, cfg.Region, cfg.Credentials),
	)
	count, err := processor.Process(ctx, requiredEnv("SOURCE_BUCKET"), requiredEnv("SOURCE_KEY"))
	if err != nil {
		log.Fatalf("clean log object: %v", err)
	}
	log.Printf("indexed %d telemetry events", count)
}

func requiredEnv(name string) string {
	value := os.Getenv(name)
	if value == "" {
		log.Fatalf("%s is required", name)
	}
	return value
}
