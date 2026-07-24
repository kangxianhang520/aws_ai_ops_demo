package main

import (
	"context"
	"log"
	"os"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/rollback"
)

func main() {
	ctx := context.Background()
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		log.Fatalf("load AWS config: %v", err)
	}
	params := rollback.NewSSMReader(ssm.NewFromConfig(cfg))
	secret, err := params.Get(ctx, os.Getenv("ROLLBACK_SIGNING_SECRET_PARAM"))
	if err != nil {
		log.Fatalf("read rollback signing secret: %v", err)
	}
	token, err := params.Get(ctx, os.Getenv("GITHUB_TOKEN_PARAM"))
	if err != nil {
		log.Fatalf("read GitHub token: %v", err)
	}
	store := rollback.NewStore(dynamodb.NewFromConfig(cfg), requiredEnv("STATE_TABLE"))
	dispatcher := rollback.NewGitHubDispatcher(os.Getenv("GITHUB_REPO"), token, os.Getenv("ROLLBACK_WORKFLOW"))
	handler := rollback.NewHandler(store, dispatcher, secret)
	lambda.Start(handler.Handle)
}

func requiredEnv(name string) string {
	value := os.Getenv(name)
	if value == "" {
		log.Fatalf("%s is required", name)
	}
	return value
}
