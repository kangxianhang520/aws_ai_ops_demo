package main

import (
	"context"
	"log"
	"os"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/leaderboard"
)

func main() {
	cfg, err := config.LoadDefaultConfig(context.Background())
	if err != nil {
		log.Fatalf("load AWS config: %v", err)
	}
	tableName := os.Getenv("TABLE_NAME")
	if tableName == "" {
		log.Fatal("TABLE_NAME is required")
	}
	store := leaderboard.NewDynamoStore(dynamodb.NewFromConfig(cfg), tableName)
	handler := leaderboard.NewHandler(store, os.Getenv("CORS_ORIGIN"), os.Getenv("AWS_LAMBDA_FUNCTION_VERSION"))
	lambda.Start(handler.Handle)
}
