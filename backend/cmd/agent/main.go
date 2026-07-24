package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
	"github.com/aws/aws-sdk-go-v2/service/synthetics"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/agent"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/notify"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/rollback"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/searchstore"
)

func main() {
	ctx := context.Background()
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		log.Fatalf("load AWS config: %v", err)
	}
	environment := mustEnv("ENVIRONMENT")
	tools := agent.NewAWSTools(
		cloudwatch.NewFromConfig(cfg),
		cloudwatchlogs.NewFromConfig(cfg),
		cloudformation.NewFromConfig(cfg),
		synthetics.NewFromConfig(cfg),
		searchstore.New(mustEnv("OPENSEARCH_ENDPOINT"), cfg.Region, cfg.Credentials),
		agent.ToolEnv{
			APIName:                 "aiops-demo-" + environment,
			Stage:                   environment,
			StackName:               mustEnv("STACK_NAME"),
			CanaryName:              mustEnv("CANARY_NAME"),
			LeaderboardFunctionName: mustEnv("LEADERBOARD_FUNCTION_NAME"),
			OpenSearchDomainName:    mustEnv("OPENSEARCH_DOMAIN_NAME"),
			AWSAccountID:            mustEnv("AWS_ACCOUNT_ID"),
			AlarmPrefix:             "aiops-" + environment,
			LogGroups: map[string]string{
				"leaderboard": mustEnv("LEADERBOARD_LOG_GROUP"),
				"notifier":    mustEnv("NOTIFIER_LOG_GROUP"),
			},
		},
	)
	ssmClient := ssm.NewFromConfig(cfg)
	engine := agent.NewResilientInvestigator(
		agent.NewOpenAICompatibleEngine(
			&http.Client{Timeout: 90 * time.Second},
			mustEnv("LLM_BASE_URL"),
			readParameter(ctx, ssmClient, mustEnv("LLM_API_KEY_PARAM")),
			mustEnv("LLM_MODEL"),
			tools.Tools(),
		),
	)
	messenger := notify.NewClient(
		readParameter(ctx, ssmClient, os.Getenv("DINGTALK_WEBHOOK_PARAM")),
		readParameter(ctx, ssmClient, os.Getenv("DINGTALK_SECRET_PARAM")),
	)
	issues := agent.NewGitHubClient(os.Getenv("GITHUB_REPO"), readParameter(ctx, ssmClient, os.Getenv("GITHUB_TOKEN_PARAM")))
	if !issues.Configured() {
		log.Print("GitHub 未配置，工单功能降级为跳过")
	}
	dynamoClient := dynamodb.NewFromConfig(cfg)
	stateTable := mustEnv("STATE_TABLE")
	state := agent.NewStateStore(dynamoClient, stateTable)
	rollbackPlanner := rollback.NewPlanner(
		rollback.NewStore(dynamoClient, stateTable),
		rollback.NewSSMReader(ssmClient),
		rollback.PlannerConfig{
			Environment: environment, ConfirmationBaseURL: os.Getenv("ROLLBACK_CONFIRMATION_URL"),
			PreviousSHAParameter: os.Getenv("PREVIOUS_GOOD_SHA_PARAM"), SigningSecretParameter: os.Getenv("ROLLBACK_SIGNING_SECRET_PARAM"),
		},
	)
	handler := agent.NewHandler(engine, messenger, issues, tools, state, environment, rollbackPlanner)

	// 同一个函数承接两种触发：SQS 告警消费与 EventBridge 定时巡检。
	lambda.Start(func(ctx context.Context, raw json.RawMessage) error {
		var probe struct {
			Records []json.RawMessage `json:"Records"`
			Patrol  bool              `json:"patrol"`
		}
		if err := json.Unmarshal(raw, &probe); err != nil {
			return fmt.Errorf("parse event: %w", err)
		}
		if probe.Patrol {
			return handler.HandlePatrol(ctx)
		}
		if len(probe.Records) > 0 {
			var event events.SQSEvent
			if err := json.Unmarshal(raw, &event); err != nil {
				return fmt.Errorf("parse sqs event: %w", err)
			}
			return handler.HandleSQS(ctx, event)
		}
		return fmt.Errorf("unrecognized event payload")
	})
}

func mustEnv(name string) string {
	value := os.Getenv(name)
	if value == "" {
		log.Fatalf("%s is required", name)
	}
	return value
}

func readParameter(ctx context.Context, client *ssm.Client, name string) string {
	if name == "" {
		return ""
	}
	result, err := client.GetParameter(ctx, &ssm.GetParameterInput{Name: aws.String(name), WithDecryption: aws.Bool(true)})
	if err != nil {
		var notFound *ssmtypes.ParameterNotFound
		if errors.As(err, &notFound) {
			return ""
		}
		log.Fatalf("read SSM parameter %s: %v", name, err)
	}
	return aws.ToString(result.Parameter.Value)
}
