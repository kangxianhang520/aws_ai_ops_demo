package main

import (
	"context"
	"log"
	"os"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/codedeploy"
	awslambda "github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/pretraffic"
)

func main() {
	cfg, err := config.LoadDefaultConfig(context.Background())
	if err != nil {
		log.Fatalf("load AWS config: %v", err)
	}
	validator := pretraffic.New(
		awslambda.NewFromConfig(cfg),
		codedeploy.NewFromConfig(cfg),
		mustEnv("TARGET_FUNCTION_VERSION"),
	)
	lambda.Start(validator.Handle)
}

func mustEnv(name string) string {
	value := os.Getenv(name)
	if value == "" {
		log.Fatalf("%s is required", name)
	}
	return value
}
