package rollback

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

const (
	StatusPending     = "pending"
	StatusDispatching = "dispatching"
	StatusDispatched  = "dispatched"
)

type Request struct {
	ID          string
	AlarmName   string
	TargetSHA   string
	Environment string
	IssueNumber int
	Status      string
	CreatedAt   time.Time
	ExpiresAt   time.Time
}

type DynamoDBAPI interface {
	PutItem(context.Context, *dynamodb.PutItemInput, ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
	GetItem(context.Context, *dynamodb.GetItemInput, ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	UpdateItem(context.Context, *dynamodb.UpdateItemInput, ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error)
}

type Store struct {
	client DynamoDBAPI
	table  string
	now    func() time.Time
}

func NewStore(client DynamoDBAPI, table string) *Store {
	return &Store{client: client, table: table, now: time.Now}
}

func (s *Store) Create(ctx context.Context, request Request) error {
	_, err := s.client.PutItem(ctx, &dynamodb.PutItemInput{
		TableName:           aws.String(s.table),
		ConditionExpression: aws.String("attribute_not_exists(pk)"),
		Item: map[string]types.AttributeValue{
			"pk":          &types.AttributeValueMemberS{Value: "rollback#" + request.ID},
			"alarmName":   &types.AttributeValueMemberS{Value: request.AlarmName},
			"targetSha":   &types.AttributeValueMemberS{Value: request.TargetSHA},
			"environment": &types.AttributeValueMemberS{Value: request.Environment},
			"issueNumber": &types.AttributeValueMemberN{Value: strconv.Itoa(request.IssueNumber)},
			"status":      &types.AttributeValueMemberS{Value: StatusPending},
			"createdAt":   &types.AttributeValueMemberS{Value: request.CreatedAt.UTC().Format(time.RFC3339Nano)},
			"expiresAt":   &types.AttributeValueMemberN{Value: strconv.FormatInt(request.ExpiresAt.Unix(), 10)},
		},
	})
	if err != nil {
		return fmt.Errorf("create rollback request: %w", err)
	}
	return nil
}

func (s *Store) Get(ctx context.Context, id string) (*Request, error) {
	result, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      aws.String(s.table),
		Key:            map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: "rollback#" + id}},
		ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		return nil, fmt.Errorf("get rollback request: %w", err)
	}
	if result.Item == nil {
		return nil, nil
	}
	request := parseRequest(id, result.Item)
	return &request, nil
}

// Claim atomically changes pending -> dispatching and rejects expired/replayed confirmations.
func (s *Store) Claim(ctx context.Context, id string) (bool, error) {
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                aws.String(s.table),
		Key:                      map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: "rollback#" + id}},
		UpdateExpression:         aws.String("SET #status = :dispatching"),
		ConditionExpression:      aws.String("#status = :pending AND expiresAt >= :now"),
		ExpressionAttributeNames: map[string]string{"#status": "status"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":pending":     &types.AttributeValueMemberS{Value: StatusPending},
			":dispatching": &types.AttributeValueMemberS{Value: StatusDispatching},
			":now":         &types.AttributeValueMemberN{Value: strconv.FormatInt(s.now().Unix(), 10)},
		},
	})
	if err == nil {
		return true, nil
	}
	var conditional *types.ConditionalCheckFailedException
	if errors.As(err, &conditional) {
		return false, nil
	}
	return false, fmt.Errorf("claim rollback request: %w", err)
}

func (s *Store) Complete(ctx context.Context, id string) error {
	return s.setStatus(ctx, id, StatusDispatching, StatusDispatched)
}

func (s *Store) Release(ctx context.Context, id string) error {
	return s.setStatus(ctx, id, StatusDispatching, StatusPending)
}

func (s *Store) setStatus(ctx context.Context, id, from, to string) error {
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                aws.String(s.table),
		Key:                      map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: "rollback#" + id}},
		UpdateExpression:         aws.String("SET #status = :to"),
		ConditionExpression:      aws.String("#status = :from"),
		ExpressionAttributeNames: map[string]string{"#status": "status"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":from": &types.AttributeValueMemberS{Value: from},
			":to":   &types.AttributeValueMemberS{Value: to},
		},
	})
	if err != nil {
		return fmt.Errorf("set rollback request %s status to %s: %w", id, to, err)
	}
	return nil
}

func parseRequest(id string, item map[string]types.AttributeValue) Request {
	request := Request{ID: id}
	if value, ok := item["alarmName"].(*types.AttributeValueMemberS); ok {
		request.AlarmName = value.Value
	}
	if value, ok := item["targetSha"].(*types.AttributeValueMemberS); ok {
		request.TargetSHA = value.Value
	}
	if value, ok := item["environment"].(*types.AttributeValueMemberS); ok {
		request.Environment = value.Value
	}
	if value, ok := item["issueNumber"].(*types.AttributeValueMemberN); ok {
		request.IssueNumber, _ = strconv.Atoi(value.Value)
	}
	if value, ok := item["status"].(*types.AttributeValueMemberS); ok {
		request.Status = value.Value
	}
	if value, ok := item["createdAt"].(*types.AttributeValueMemberS); ok {
		request.CreatedAt, _ = time.Parse(time.RFC3339Nano, value.Value)
	}
	if value, ok := item["expiresAt"].(*types.AttributeValueMemberN); ok {
		expires, _ := strconv.ParseInt(value.Value, 10, 64)
		request.ExpiresAt = time.Unix(expires, 0)
	}
	return request
}
