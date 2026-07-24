package main

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/leaderboard"
)

type memoryStore struct {
	mu     sync.RWMutex
	scores map[string]leaderboard.Score
}

func (s *memoryStore) PutHigherScore(_ context.Context, score leaderboard.Score) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, exists := s.scores[score.PlayerName]
	if exists && current.Score >= score.Score {
		return false, nil
	}
	s.scores[score.PlayerName] = score
	return true, nil
}

func (s *memoryStore) TopScores(_ context.Context, limit int32) ([]leaderboard.Score, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := make([]leaderboard.Score, 0, len(s.scores))
	for _, score := range s.scores {
		items = append(items, score)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Score > items[j].Score })
	if len(items) > int(limit) {
		items = items[:limit]
	}
	return items, nil
}

func main() {
	now := time.Now().UTC()
	store := &memoryStore{scores: map[string]leaderboard.Score{
		"Nova":  {PlayerName: "Nova", Score: 128400, UpdatedAt: now.Add(-4 * time.Minute).Format(time.RFC3339)},
		"Orion": {PlayerName: "Orion", Score: 96500, UpdatedAt: now.Add(-18 * time.Minute).Format(time.RFC3339)},
		"Luna":  {PlayerName: "Luna", Score: 81200, UpdatedAt: now.Add(-31 * time.Minute).Format(time.RFC3339)},
	}}
	handler := leaderboard.NewHandler(store, "*", "local")
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	})
	mux.HandleFunc("/telemetry", telemetryHandler)
	mux.HandleFunc("/score", lambdaAdapter(handler, "/score"))
	mux.HandleFunc("/leaderboard", lambdaAdapter(handler, "/leaderboard"))
	mux.HandleFunc("/analytics", localAnalyticsHandler)
	mux.HandleFunc("/ops/status", localOpsStatusHandler)

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	server := &http.Server{Addr: "127.0.0.1:" + port, Handler: requestLogger(mux), ReadHeaderTimeout: 5 * time.Second}
	log.Printf("local API listening on http://%s", server.Addr)
	log.Fatal(server.ListenAndServe())
}

func localAnalyticsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"message": "方法不允许"})
		return
	}
	w.Header().Set("Access-Control-Allow-Origin", "*")
	if r.URL.Query().Get("scenario") == "empty" {
		writeJSON(w, http.StatusOK, map[string]any{
			"generatedAt": time.Now().UTC().Format(time.RFC3339), "hours": 24, "totalEvents": 0, "uniqueSessions": 0,
			"errorEvents": 0, "averageApiDurationMs": 0, "eventTypes": []any{}, "timeline": []any{}, "webVitals": []any{},
		})
		return
	}
	now := time.Now().UTC().Truncate(time.Hour)
	timeline := make([]map[string]any, 0, 12)
	for index, count := range []int{18, 25, 21, 32, 47, 55, 61, 83, 74, 96, 118, 105} {
		timeline = append(timeline, map[string]any{
			"time":  now.Add(time.Duration(index-11) * time.Hour).Format(time.RFC3339),
			"count": count, "errorCount": []int{0, 0, 1, 0, 1, 2, 2, 5, 3, 8, 11, 6}[index],
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"generatedAt": time.Now().UTC().Format(time.RFC3339), "hours": 24, "totalEvents": 735, "uniqueSessions": 94,
		"errorEvents": 39, "averageApiDurationMs": 184.6,
		"eventTypes": []map[string]any{
			{"name": "api_performance", "count": 228}, {"name": "game_started", "count": 146},
			{"name": "web_vital", "count": 131}, {"name": "enemy_destroyed", "count": 102},
			{"name": "game_over", "count": 89}, {"name": "api_error", "count": 25},
		},
		"timeline": timeline,
		"webVitals": []map[string]any{
			{"name": "FCP", "average": 942.0, "count": 35}, {"name": "LCP", "average": 1768.0, "count": 32},
			{"name": "CLS", "average": 0.041, "count": 31}, {"name": "INP", "average": 126.0, "count": 33},
		},
	})
}

func localOpsStatusHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"message": "方法不允许"})
		return
	}
	w.Header().Set("Access-Control-Allow-Origin", "*")
	if r.URL.Query().Get("scenario") == "empty" {
		writeJSON(w, http.StatusOK, map[string]any{
			"generatedAt": time.Now().UTC().Format(time.RFC3339), "alarms": []any{}, "incidents": []any{},
			"deployment": map[string]any{"currentSha": "local", "previousSha": "", "deployedAt": "", "repositoryUrl": ""},
		})
		return
	}
	now := time.Now().UTC()
	writeJSON(w, http.StatusOK, map[string]any{
		"generatedAt": now.Format(time.RFC3339),
		"alarms": []map[string]any{
			{
				"name": "aiops-local-api-5xx", "state": "ALARM", "description": "API Gateway 5XX 错误数量异常",
				"reason": "最近 5 分钟检测到 12 次 5XX，超过阈值 5", "updatedAt": now.Add(-7 * time.Minute).Format(time.RFC3339),
			},
			{
				"name": "aiops-local-latency-anomaly", "state": "INSUFFICIENT_DATA", "description": "排行榜延迟偏离历史波动范围",
				"reason": "正在等待更多采样", "updatedAt": now.Add(-22 * time.Minute).Format(time.RFC3339),
			},
			{
				"name": "aiops-local-cleaner-task-failures", "state": "OK", "description": "ECS 日志清洗容器连续失败",
				"reason": "阈值内", "updatedAt": now.Add(-48 * time.Minute).Format(time.RFC3339),
			},
		},
		"incidents": []map[string]any{
			{
				"alarmName": "aiops-local-api-5xx", "status": "open",
				"analysis":    "**根因**\n最近部署修改了排行榜查询路径，空结果分支发生 nil 解引用。\n\n**证据**\n错误从 c5c3ea2 发布后开始，Lambda 日志中的 panic 与 5XX 曲线同步。",
				"issueNumber": 7, "issueUrl": "https://github.com/kangxianhang520/aws_ai_ops_demo/pull/7", "issueStatus": "open",
				"openedAt": now.Add(-26 * time.Minute).Format(time.RFC3339), "rollbackRecommended": true,
				"rollbackTargetSha": "4f9df0edf399304c98fcf8c92b40c0150fafbbc2",
			},
			{
				"alarmName": "aiops-local-cleaner-task-failures", "status": "recovered",
				"analysis":    "**根因**\n一批遥测事件时间格式无效，清洗容器按设计重试三次后进入运行时 DLQ。修复数据后复检通过。",
				"issueNumber": 5, "issueUrl": "https://github.com/kangxianhang520/aws_ai_ops_demo/issues/5", "issueStatus": "recovered",
				"openedAt": now.Add(-3 * time.Hour).Format(time.RFC3339), "recoveredAt": now.Add(-2 * time.Hour).Format(time.RFC3339),
				"rollbackRecommended": false,
			},
		},
		"deployment": map[string]any{
			"currentSha":    "c5c3ea2db28ecb88e1b06dc623eefe3daac3e958",
			"previousSha":   "4f9df0edf399304c98fcf8c92b40c0150fafbbc2",
			"deployedAt":    now.Add(-41 * time.Minute).Format(time.RFC3339),
			"repositoryUrl": "https://github.com/kangxianhang520/aws_ai_ops_demo",
		},
	})
}

func lambdaAdapter(handler *leaderboard.Handler, resource string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"message": "请求过大"})
			return
		}
		query := map[string]string{}
		for key, values := range r.URL.Query() {
			if len(values) > 0 {
				query[key] = values[0]
			}
		}
		response, invokeErr := handler.Handle(r.Context(), events.APIGatewayProxyRequest{
			HTTPMethod: r.Method, Resource: resource, Path: resource, Body: string(body), QueryStringParameters: query,
		})
		if invokeErr != nil {
			log.Printf("handler error: %v", invokeErr)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"message": "服务异常"})
			return
		}
		for key, value := range response.Headers {
			w.Header().Set(key, value)
		}
		w.WriteHeader(response.StatusCode)
		_, _ = io.WriteString(w, response.Body)
	}
}

func telemetryHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodOptions {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "content-type")
		w.Header().Set("Access-Control-Allow-Methods", "POST,OPTIONS")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"message": "方法不允许"})
		return
	}
	var payload struct {
		SchemaVersion int               `json:"schemaVersion"`
		Events        []json.RawMessage `json:"events"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := decoder.Decode(&payload); err != nil || payload.SchemaVersion != 1 || len(payload.Events) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"message": "埋点批次无效"})
		return
	}
	w.Header().Set("Access-Control-Allow-Origin", "*")
	writeJSON(w, http.StatusAccepted, map[string]any{"accepted": true, "count": len(payload.Events)})
}

func requestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.Printf("%s %s", r.Method, r.URL.RequestURI())
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, value map[string]any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
