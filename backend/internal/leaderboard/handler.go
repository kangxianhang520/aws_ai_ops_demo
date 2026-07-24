package leaderboard

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

var playerNamePattern = regexp.MustCompile(`^[\p{L}\p{N}_. -]{1,24}$`)

type Score struct {
	PlayerName string `json:"playerName"`
	Score      int64  `json:"score"`
	UpdatedAt  string `json:"updatedAt"`
	RequestID  string `json:"-"`
}

type Store interface {
	PutHigherScore(context.Context, Score) (bool, error)
	TopScores(context.Context, int32) ([]Score, error)
}

type Handler struct {
	store      Store
	corsOrigin string
	version    string
	now        func() time.Time
}

func NewHandler(store Store, corsOrigin string, versions ...string) *Handler {
	if corsOrigin == "" {
		corsOrigin = "*"
	}
	version := "local"
	if len(versions) > 0 && strings.TrimSpace(versions[0]) != "" {
		version = strings.TrimSpace(versions[0])
	}
	return &Handler{store: store, corsOrigin: corsOrigin, version: version, now: time.Now}
}

func (h *Handler) Handle(ctx context.Context, request events.APIGatewayProxyRequest) (events.APIGatewayProxyResponse, error) {
	route := request.Resource
	if route == "" {
		route = request.Path
	}
	switch {
	case request.HTTPMethod == "OPTIONS":
		return h.response(204, map[string]any{}), nil
	case request.HTTPMethod == "POST" && strings.HasSuffix(route, "/score"):
		return h.submit(ctx, request)
	case request.HTTPMethod == "GET" && strings.HasSuffix(route, "/leaderboard"):
		return h.leaderboard(ctx, request)
	default:
		return h.response(404, map[string]any{"message": "接口不存在"}), nil
	}
}

func (h *Handler) submit(ctx context.Context, request events.APIGatewayProxyRequest) (events.APIGatewayProxyResponse, error) {
	var input struct {
		RequestID  string `json:"requestId"`
		PlayerName string `json:"playerName"`
		Score      int64  `json:"score"`
	}
	if err := json.Unmarshal([]byte(request.Body), &input); err != nil {
		return h.response(400, map[string]any{"message": "请求内容无效"}), nil
	}
	input.PlayerName = strings.TrimSpace(input.PlayerName)
	if !playerNamePattern.MatchString(input.PlayerName) {
		return h.response(400, map[string]any{"message": "玩家代号须为 1 到 24 个常用字符"}), nil
	}
	if input.RequestID == "" || len(input.RequestID) > 64 {
		return h.response(400, map[string]any{"message": "requestId 无效"}), nil
	}
	if input.Score < 0 || input.Score > 10_000_000 {
		return h.response(400, map[string]any{"message": "分数超出允许范围"}), nil
	}

	score := Score{
		PlayerName: input.PlayerName,
		Score:      input.Score,
		UpdatedAt:  h.now().UTC().Format(time.RFC3339Nano),
		RequestID:  input.RequestID,
	}
	updated, err := h.store.PutHigherScore(ctx, score)
	if err != nil {
		log.Printf("put score: %v", err)
		return h.response(500, map[string]any{"message": "成绩保存失败"}), nil
	}
	return h.response(200, map[string]any{
		"updated": updated, "playerName": score.PlayerName, "score": score.Score,
	}), nil
}

func (h *Handler) leaderboard(ctx context.Context, request events.APIGatewayProxyRequest) (events.APIGatewayProxyResponse, error) {
	limit := int64(20)
	if raw := request.QueryStringParameters["limit"]; raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 32)
		if err != nil {
			return h.response(400, map[string]any{"message": "limit 必须是整数"}), nil
		}
		limit = parsed
	}
	if limit < 1 {
		limit = 1
	}
	if limit > 100 {
		limit = 100
	}
	items, err := h.store.TopScores(ctx, int32(limit))
	if err != nil {
		log.Printf("query scores: %v", err)
		return h.response(500, map[string]any{"message": "排行榜加载失败"}), nil
	}
	return h.response(200, map[string]any{"items": items}), nil
}

func (h *Handler) response(status int, body map[string]any) events.APIGatewayProxyResponse {
	payload, _ := json.Marshal(body)
	return events.APIGatewayProxyResponse{
		StatusCode: status,
		Headers: map[string]string{
			"access-control-allow-origin":   h.corsOrigin,
			"access-control-allow-headers":  "content-type",
			"access-control-allow-methods":  "GET,POST,OPTIONS",
			"access-control-expose-headers": "x-aiops-function-version",
			"content-type":                  "application/json; charset=utf-8",
			"x-aiops-function-version":      h.version,
		},
		Body: string(payload),
	}
}

type DynamoDBAPI interface {
	UpdateItem(context.Context, *dynamodb.UpdateItemInput, ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error)
	Query(context.Context, *dynamodb.QueryInput, ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
}

type DynamoStore struct {
	client    DynamoDBAPI
	tableName string
}

func NewDynamoStore(client DynamoDBAPI, tableName string) *DynamoStore {
	return &DynamoStore{client: client, tableName: tableName}
}

func (s *DynamoStore) PutHigherScore(ctx context.Context, score Score) (bool, error) {
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:           aws.String(s.tableName),
		Key:                 map[string]types.AttributeValue{"playerName": &types.AttributeValueMemberS{Value: score.PlayerName}},
		UpdateExpression:    aws.String("SET board = :board, score = :score, updatedAt = :updated, requestId = :request"),
		ConditionExpression: aws.String("attribute_not_exists(score) OR score < :score"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":board":   &types.AttributeValueMemberS{Value: "GLOBAL"},
			":score":   &types.AttributeValueMemberN{Value: strconv.FormatInt(score.Score, 10)},
			":updated": &types.AttributeValueMemberS{Value: score.UpdatedAt},
			":request": &types.AttributeValueMemberS{Value: score.RequestID},
		},
	})
	if err == nil {
		return true, nil
	}
	var conditional *types.ConditionalCheckFailedException
	if errors.As(err, &conditional) {
		return false, nil
	}
	return false, err
}

func (s *DynamoStore) TopScores(ctx context.Context, limit int32) ([]Score, error) {
	result, err := s.client.Query(ctx, &dynamodb.QueryInput{
		TableName:                 aws.String(s.tableName),
		IndexName:                 aws.String("score-index"),
		KeyConditionExpression:    aws.String("board = :board"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":board": &types.AttributeValueMemberS{Value: "GLOBAL"}},
		ProjectionExpression:      aws.String("playerName, score, updatedAt"),
		ScanIndexForward:          aws.Bool(false),
		Limit:                     aws.Int32(limit),
	})
	if err != nil {
		return nil, err
	}
	items := make([]Score, 0, len(result.Items))
	for _, item := range result.Items {
		name, nameOK := item["playerName"].(*types.AttributeValueMemberS)
		rawScore, scoreOK := item["score"].(*types.AttributeValueMemberN)
		updated, updatedOK := item["updatedAt"].(*types.AttributeValueMemberS)
		if !nameOK || !scoreOK || !updatedOK {
			continue
		}
		value, parseErr := strconv.ParseInt(rawScore.Value, 10, 64)
		if parseErr != nil {
			continue
		}
		items = append(items, Score{PlayerName: name.Value, Score: value, UpdatedAt: updated.Value})
	}
	return items, nil
}
