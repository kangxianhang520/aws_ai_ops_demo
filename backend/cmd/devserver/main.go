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
	store := &memoryStore{scores: map[string]leaderboard.Score{}}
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
	writeJSON(w, http.StatusOK, map[string]any{
		"generatedAt": time.Now().UTC().Format(time.RFC3339), "hours": 24, "totalEvents": 0, "uniqueSessions": 0,
		"errorEvents": 0, "averageApiDurationMs": 0, "eventTypes": []any{}, "timeline": []any{}, "webVitals": []any{},
	})
}

func localOpsStatusHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"message": "方法不允许"})
		return
	}
	w.Header().Set("Access-Control-Allow-Origin", "*")
	writeJSON(w, http.StatusOK, map[string]any{
		"generatedAt": time.Now().UTC().Format(time.RFC3339),
		"alarms":      []any{},
		"incidents":   []any{},
		"deployment": map[string]any{
			"currentSha": "local", "previousSha": "", "deployedAt": "", "repositoryUrl": "",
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
