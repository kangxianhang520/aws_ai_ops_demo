package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
)

// Tool 是侦探腰上的一把"只能看、不能改"的钥匙。
type Tool struct {
	Name        string
	Description string
	Schema      map[string]any
	Run         func(ctx context.Context, input json.RawMessage) (string, error)
}

// OpenAICompatibleEngine 驱动 OpenAI Chat Completions 兼容接口的工具循环：
// 模型索要证据 → 执行只读工具 → 回填结果，直到给出结论。
// DeepSeek、OpenAI 以及其他兼容服务只需要替换 baseURL、API Key 和模型名。
type OpenAICompatibleEngine struct {
	client   *http.Client
	endpoint string
	apiKey   string
	model    string
	tools    []Tool
	maxTurns int
}

type chatCompletionRequest struct {
	Model     string        `json:"model"`
	Messages  []chatMessage `json:"messages"`
	Tools     []chatTool    `json:"tools,omitempty"`
	MaxTokens int           `json:"max_tokens,omitempty"`
	Stream    bool          `json:"stream"`
}

type chatMessage struct {
	Role             string         `json:"role"`
	Content          string         `json:"content"`
	ReasoningContent string         `json:"reasoning_content,omitempty"`
	ToolCalls        []chatToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string         `json:"tool_call_id,omitempty"`
}

type chatTool struct {
	Type     string           `json:"type"`
	Function chatToolFunction `json:"function"`
}

type chatToolFunction struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
	Arguments   string         `json:"arguments,omitempty"`
}

type chatToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Function chatToolFunction `json:"function"`
}

type chatCompletionResponse struct {
	Choices []struct {
		Message      chatMessage `json:"message"`
		FinishReason string      `json:"finish_reason"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error,omitempty"`
}

func NewOpenAICompatibleEngine(client *http.Client, baseURL, apiKey, model string, tools []Tool) *OpenAICompatibleEngine {
	if client == nil {
		client = http.DefaultClient
	}
	return &OpenAICompatibleEngine{
		client:   client,
		endpoint: strings.TrimRight(baseURL, "/") + "/chat/completions",
		apiKey:   strings.TrimSpace(apiKey),
		model:    model,
		tools:    tools,
		maxTurns: 8,
	}
}

func (e *OpenAICompatibleEngine) Investigate(ctx context.Context, system, prompt string) (string, error) {
	if e.apiKey == "" {
		return "", fmt.Errorf("LLM API key is not configured")
	}
	if e.model == "" {
		return "", fmt.Errorf("LLM model is not configured")
	}

	messages := []chatMessage{
		{Role: "system", Content: system},
		{Role: "user", Content: prompt},
	}
	tools := make([]chatTool, 0, len(e.tools))
	for _, tool := range e.tools {
		tools = append(tools, chatTool{Type: "function", Function: chatToolFunction{
			Name: tool.Name, Description: tool.Description, Parameters: tool.Schema,
		}})
	}

	for turn := 0; turn < e.maxTurns; turn++ {
		message, finishReason, err := e.complete(ctx, chatCompletionRequest{
			Model: e.model, Messages: messages, Tools: tools, MaxTokens: 2000, Stream: false,
		})
		if err != nil {
			return "", err
		}
		messages = append(messages, message)
		if len(message.ToolCalls) == 0 {
			answer := strings.TrimSpace(message.Content)
			if answer == "" {
				return "", fmt.Errorf("LLM returned no content (finish_reason=%s)", finishReason)
			}
			return answer, nil
		}

		for _, call := range message.ToolCalls {
			messages = append(messages, chatMessage{
				Role: "tool", Content: e.runTool(ctx, call), ToolCallID: call.ID,
			})
		}
	}
	return "", fmt.Errorf("investigation exceeded %d turns", e.maxTurns)
}

func (e *OpenAICompatibleEngine) complete(ctx context.Context, payload chatCompletionRequest) (chatMessage, string, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return chatMessage{}, "", fmt.Errorf("encode LLM request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.endpoint, bytes.NewReader(body))
	if err != nil {
		return chatMessage{}, "", fmt.Errorf("build LLM request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+e.apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	response, err := e.client.Do(req)
	if err != nil {
		return chatMessage{}, "", fmt.Errorf("call LLM API: %w", err)
	}
	defer response.Body.Close()
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return chatMessage{}, "", fmt.Errorf("read LLM response: %w", err)
	}
	var result chatCompletionResponse
	if err := json.Unmarshal(responseBody, &result); err != nil {
		return chatMessage{}, "", fmt.Errorf("decode LLM response (http=%d): %w", response.StatusCode, err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		message := strings.TrimSpace(string(responseBody))
		if result.Error != nil && result.Error.Message != "" {
			message = result.Error.Message
		}
		return chatMessage{}, "", fmt.Errorf("LLM API rejected request: http=%d message=%s", response.StatusCode, message)
	}
	if len(result.Choices) == 0 {
		return chatMessage{}, "", fmt.Errorf("LLM API returned no choices")
	}
	return result.Choices[0].Message, result.Choices[0].FinishReason, nil
}

func (e *OpenAICompatibleEngine) runTool(ctx context.Context, call chatToolCall) string {
	name := call.Function.Name
	input := json.RawMessage(call.Function.Arguments)
	if len(input) == 0 {
		input = json.RawMessage(`{}`)
	}
	tool := e.findTool(name)
	if tool == nil {
		return fmt.Sprintf("unknown tool %s", name)
	}
	if !json.Valid(input) {
		return "invalid tool input: arguments are not valid JSON"
	}
	log.Printf("tool=%s input=%s", name, string(input))
	result, err := tool.Run(ctx, input)
	if err != nil {
		return "tool error: " + err.Error()
	}
	return result
}

func (e *OpenAICompatibleEngine) findTool(name string) *Tool {
	for i := range e.tools {
		if e.tools[i].Name == name {
			return &e.tools[i]
		}
	}
	return nil
}
