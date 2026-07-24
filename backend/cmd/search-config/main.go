package main

import (
	"context"
	"fmt"
	"os"

	"github.com/aws/aws-lambda-go/cfn"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/searchconfig"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/searchstore"
)

var configure func(context.Context) error

func main() {
	cfg, err := config.LoadDefaultConfig(context.Background())
	if err != nil {
		panic(fmt.Errorf("load AWS config: %w", err))
	}
	manager := searchconfig.New(searchstore.New(requiredEnv("OPENSEARCH_ENDPOINT"), cfg.Region, cfg.Credentials))
	configure = manager.Ensure
	lambda.Start(cfn.LambdaWrap(handle))
}

func handle(ctx context.Context, event cfn.Event) (string, map[string]interface{}, error) {
	physicalID := event.PhysicalResourceID
	if physicalID == "" {
		physicalID = "telemetry-search-configuration"
	}
	if event.RequestType == cfn.RequestDelete {
		return physicalID, nil, nil
	}
	if err := configure(ctx); err != nil {
		return physicalID, nil, err
	}
	return physicalID, map[string]interface{}{"PolicyId": "telemetry-retention", "TemplateId": "telemetry-v1"}, nil
}

func requiredEnv(name string) string {
	value := os.Getenv(name)
	if value == "" {
		panic(name + " is required")
	}
	return value
}
