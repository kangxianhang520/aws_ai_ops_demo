package main

import (
	"context"
	"errors"
	"log"
	"os"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/ssm/types"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/notify"
)

func main() {
	cfg, err := config.LoadDefaultConfig(context.Background())
	if err != nil {
		log.Fatalf("load AWS config: %v", err)
	}
	ssmClient := ssm.NewFromConfig(cfg)
	webhook := readParameter(ssmClient, os.Getenv("DINGTALK_WEBHOOK_PARAM"))
	secret := readParameter(ssmClient, os.Getenv("DINGTALK_SECRET_PARAM"))
	client := notify.NewClient(webhook, secret)
	if !client.Configured() {
		log.Print("DingTalk webhook 未配置，通知将只写入日志")
	}
	lambda.Start(func(ctx context.Context, event events.SNSEvent) error {
		return handle(ctx, client, event)
	})
}

// handle 逐条翻译 SNS 记录；单条失败返回错误让 Lambda 重试，避免整批静默丢失。
func handle(ctx context.Context, client *notify.Client, event events.SNSEvent) error {
	for _, record := range event.Records {
		alarm, err := notify.ParseAlarm(record.SNS.Message)
		if err != nil {
			// 非告警格式的消息（如订阅确认）记录后跳过，不值得重试。
			log.Printf("skip non-alarm message %s: %v", record.SNS.MessageID, err)
			continue
		}
		card := notify.BuildCard(alarm)
		log.Printf("alarm=%s state=%s->%s", alarm.AlarmName, alarm.OldStateValue, alarm.NewStateValue)
		if !client.Configured() {
			continue
		}
		if err := client.Send(ctx, card); err != nil {
			return err
		}
	}
	return nil
}

// readParameter 读取 SSM 参数；参数不存在视为未配置而不是启动失败，保证栈可以先部署后配密钥。
func readParameter(client *ssm.Client, name string) string {
	if name == "" {
		return ""
	}
	result, err := client.GetParameter(context.Background(), &ssm.GetParameterInput{
		Name: aws.String(name), WithDecryption: aws.Bool(true),
	})
	if err != nil {
		var notFound *types.ParameterNotFound
		if errors.As(err, &notFound) {
			return ""
		}
		log.Fatalf("read SSM parameter %s: %v", name, err)
	}
	return aws.ToString(result.Parameter.Value)
}
