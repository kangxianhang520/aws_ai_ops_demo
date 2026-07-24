package main

import (
	"context"
	"log"
	"os"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/analytics"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/searchstore"
)

func main() {
	cfg, err := config.LoadDefaultConfig(context.Background())
	if err != nil {
		log.Fatalf("load AWS config: %v", err)
	}
	endpoint := os.Getenv("OPENSEARCH_ENDPOINT")
	if endpoint == "" {
		log.Fatal("OPENSEARCH_ENDPOINT is required")
	}
	handler := analytics.NewHandler(searchstore.New(endpoint, cfg.Region, cfg.Credentials), os.Getenv("CORS_ORIGIN"))
	lambda.Start(handler.Handle)
}
