package main

import (
	"context"
	"log"
	"os"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/agent"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/opsstatus"
)

func main() {
	cfg, err := config.LoadDefaultConfig(context.Background())
	if err != nil {
		log.Fatalf("load AWS config: %v", err)
	}
	environment := requiredEnv("ENVIRONMENT")
	state := agent.NewStateStore(dynamodb.NewFromConfig(cfg), requiredEnv("STATE_TABLE"))
	handler := opsstatus.NewHandler(
		cloudwatch.NewFromConfig(cfg), cloudformation.NewFromConfig(cfg), ssm.NewFromConfig(cfg), state,
		"aiops-"+environment+"-", requiredEnv("STACK_NAME"),
		requiredEnv("LAST_GOOD_SHA_PARAM"), requiredEnv("PREVIOUS_GOOD_SHA_PARAM"),
		os.Getenv("GITHUB_REPO"), os.Getenv("CORS_ORIGIN"),
	)
	lambda.Start(handler.Handle)
}

func requiredEnv(name string) string {
	value := os.Getenv(name)
	if value == "" {
		log.Fatalf("%s is required", name)
	}
	return value
}
