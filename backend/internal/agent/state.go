package agent

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// Incident 对应架构图 "GitHub Issue 工单：去重 + 生命周期"——同一告警只开一张单。
type Incident struct {
	AlarmName           string
	IssueNumber         int
	IssueURL            string
	OpenedAt            time.Time
	RecoveredAt         time.Time
	Status              string
	Analysis            string
	RollbackRecommended bool
	RollbackTargetSHA   string
	Escalated           bool
}

type StateDynamoDBAPI interface {
	PutItem(context.Context, *dynamodb.PutItemInput, ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
	GetItem(context.Context, *dynamodb.GetItemInput, ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	DeleteItem(context.Context, *dynamodb.DeleteItemInput, ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error)
	UpdateItem(context.Context, *dynamodb.UpdateItemInput, ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error)
	Scan(context.Context, *dynamodb.ScanInput, ...func(*dynamodb.Options)) (*dynamodb.ScanOutput, error)
}

type StateStore struct {
	client StateDynamoDBAPI
	table  string
	now    func() time.Time
}

func NewStateStore(client StateDynamoDBAPI, table string) *StateStore {
	return &StateStore{client: client, table: table, now: time.Now}
}

// Claim 以条件写实现幂等：同一事件键只有第一次返回 true，网络抖动重投的消息不会被处理两遍。
func (s *StateStore) Claim(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	_, err := s.client.PutItem(ctx, &dynamodb.PutItemInput{
		TableName:           aws.String(s.table),
		ConditionExpression: aws.String("attribute_not_exists(pk)"),
		Item: map[string]types.AttributeValue{
			"pk":        &types.AttributeValueMemberS{Value: "event#" + key},
			"expiresAt": &types.AttributeValueMemberN{Value: strconv.FormatInt(s.now().Add(ttl).Unix(), 10)},
		},
	})
	if err == nil {
		return true, nil
	}
	var conditional *types.ConditionalCheckFailedException
	if errors.As(err, &conditional) {
		return false, nil
	}
	return false, fmt.Errorf("claim event %s: %w", key, err)
}

// Release 撤销幂等声明：处理失败时归还钥匙，让 SQS 重试能真正重新处理。
func (s *StateStore) Release(ctx context.Context, key string) error {
	_, err := s.client.DeleteItem(ctx, &dynamodb.DeleteItemInput{
		TableName: aws.String(s.table),
		Key:       map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: "event#" + key}},
	})
	if err != nil {
		return fmt.Errorf("release event %s: %w", key, err)
	}
	return nil
}

func (s *StateStore) OpenIncident(ctx context.Context, incident Incident) error {
	_, err := s.client.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(s.table),
		Item: map[string]types.AttributeValue{
			"pk":                  &types.AttributeValueMemberS{Value: "incident#" + incident.AlarmName},
			"issueNumber":         &types.AttributeValueMemberN{Value: strconv.Itoa(incident.IssueNumber)},
			"issueUrl":            &types.AttributeValueMemberS{Value: incident.IssueURL},
			"openedAt":            &types.AttributeValueMemberS{Value: incident.OpenedAt.UTC().Format(time.RFC3339)},
			"status":              &types.AttributeValueMemberS{Value: "open"},
			"analysis":            &types.AttributeValueMemberS{Value: incident.Analysis},
			"rollbackRecommended": &types.AttributeValueMemberBOOL{Value: incident.RollbackRecommended},
			"rollbackTargetSha":   &types.AttributeValueMemberS{Value: incident.RollbackTargetSHA},
			"escalated":           &types.AttributeValueMemberBOOL{Value: incident.Escalated},
		},
	})
	if err != nil {
		return fmt.Errorf("open incident %s: %w", incident.AlarmName, err)
	}
	return nil
}

func (s *StateStore) GetIncident(ctx context.Context, alarmName string) (*Incident, error) {
	result, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: aws.String(s.table),
		Key:       map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: "incident#" + alarmName}},
	})
	if err != nil {
		return nil, fmt.Errorf("get incident %s: %w", alarmName, err)
	}
	if result.Item == nil {
		return nil, nil
	}
	incident := parseIncident(alarmName, result.Item)
	if incident.Status == "recovered" {
		return nil, nil
	}
	return &incident, nil
}

func (s *StateStore) CloseIncident(ctx context.Context, alarmName string) error {
	now := s.now().UTC()
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                aws.String(s.table),
		Key:                      map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: "incident#" + alarmName}},
		UpdateExpression:         aws.String("SET #status = :status, recoveredAt = :recovered, expiresAt = :expires"),
		ExpressionAttributeNames: map[string]string{"#status": "status"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":status":    &types.AttributeValueMemberS{Value: "recovered"},
			":recovered": &types.AttributeValueMemberS{Value: now.Format(time.RFC3339)},
			":expires":   &types.AttributeValueMemberN{Value: strconv.FormatInt(now.Add(7*24*time.Hour).Unix(), 10)},
		},
	})
	if err != nil {
		return fmt.Errorf("close incident %s: %w", alarmName, err)
	}
	return nil
}

func (s *StateStore) MarkEscalated(ctx context.Context, alarmName string) error {
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                 aws.String(s.table),
		Key:                       map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: "incident#" + alarmName}},
		UpdateExpression:          aws.String("SET escalated = :true"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":true": &types.AttributeValueMemberBOOL{Value: true}},
	})
	if err != nil {
		return fmt.Errorf("escalate incident %s: %w", alarmName, err)
	}
	return nil
}

// ListOpenIncidents 用 Scan 足够：demo 里同时未恢复的事故数量极小。
func (s *StateStore) ListOpenIncidents(ctx context.Context) ([]Incident, error) {
	result, err := s.client.Scan(ctx, &dynamodb.ScanInput{
		TableName:                 aws.String(s.table),
		FilterExpression:          aws.String("begins_with(pk, :prefix)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":prefix": &types.AttributeValueMemberS{Value: "incident#"}},
	})
	if err != nil {
		return nil, fmt.Errorf("list incidents: %w", err)
	}
	incidents := make([]Incident, 0, len(result.Items))
	for _, item := range result.Items {
		pk, ok := item["pk"].(*types.AttributeValueMemberS)
		if !ok {
			continue
		}
		incident := parseIncident(pk.Value[len("incident#"):], item)
		if incident.Status != "recovered" {
			incidents = append(incidents, incident)
		}
	}
	return incidents, nil
}

// ListIncidents returns active incidents and recently recovered cards retained by TTL.
func (s *StateStore) ListIncidents(ctx context.Context) ([]Incident, error) {
	result, err := s.client.Scan(ctx, &dynamodb.ScanInput{
		TableName:                 aws.String(s.table),
		FilterExpression:          aws.String("begins_with(pk, :prefix)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":prefix": &types.AttributeValueMemberS{Value: "incident#"}},
	})
	if err != nil {
		return nil, fmt.Errorf("list incident cards: %w", err)
	}
	incidents := make([]Incident, 0, len(result.Items))
	for _, item := range result.Items {
		pk, ok := item["pk"].(*types.AttributeValueMemberS)
		if ok {
			incidents = append(incidents, parseIncident(pk.Value[len("incident#"):], item))
		}
	}
	return incidents, nil
}

func parseIncident(alarmName string, item map[string]types.AttributeValue) Incident {
	incident := Incident{AlarmName: alarmName, Status: "open"}
	if number, ok := item["issueNumber"].(*types.AttributeValueMemberN); ok {
		incident.IssueNumber, _ = strconv.Atoi(number.Value)
	}
	if url, ok := item["issueUrl"].(*types.AttributeValueMemberS); ok {
		incident.IssueURL = url.Value
	}
	if opened, ok := item["openedAt"].(*types.AttributeValueMemberS); ok {
		incident.OpenedAt, _ = time.Parse(time.RFC3339, opened.Value)
	}
	if recovered, ok := item["recoveredAt"].(*types.AttributeValueMemberS); ok {
		incident.RecoveredAt, _ = time.Parse(time.RFC3339, recovered.Value)
	}
	if status, ok := item["status"].(*types.AttributeValueMemberS); ok {
		incident.Status = status.Value
	}
	if analysis, ok := item["analysis"].(*types.AttributeValueMemberS); ok {
		incident.Analysis = analysis.Value
	}
	if recommended, ok := item["rollbackRecommended"].(*types.AttributeValueMemberBOOL); ok {
		incident.RollbackRecommended = recommended.Value
	}
	if target, ok := item["rollbackTargetSha"].(*types.AttributeValueMemberS); ok {
		incident.RollbackTargetSHA = target.Value
	}
	if escalated, ok := item["escalated"].(*types.AttributeValueMemberBOOL); ok {
		incident.Escalated = escalated.Value
	}
	return incident
}
