package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/document"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
)

// Tool 是侦探腰上的一把"只能看、不能改"的钥匙。
type Tool struct {
	Name        string
	Description string
	Schema      map[string]any
	Run         func(ctx context.Context, input json.RawMessage) (string, error)
}

type BedrockAPI interface {
	Converse(context.Context, *bedrockruntime.ConverseInput, ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error)
}

// Engine 驱动 Bedrock 的工具循环：模型索要证据 → 执行只读工具 → 回填结果，直到给出结论。
type Engine struct {
	client   BedrockAPI
	modelID  string
	tools    []Tool
	maxTurns int
}

func NewEngine(client BedrockAPI, modelID string, tools []Tool) *Engine {
	return &Engine{client: client, modelID: modelID, tools: tools, maxTurns: 8}
}

func (e *Engine) Investigate(ctx context.Context, system, prompt string) (string, error) {
	toolConfig := &types.ToolConfiguration{}
	for _, tool := range e.tools {
		toolConfig.Tools = append(toolConfig.Tools, &types.ToolMemberToolSpec{Value: types.ToolSpecification{
			Name:        aws.String(tool.Name),
			Description: aws.String(tool.Description),
			InputSchema: &types.ToolInputSchemaMemberJson{Value: document.NewLazyDocument(tool.Schema)},
		}})
	}
	messages := []types.Message{{
		Role:    types.ConversationRoleUser,
		Content: []types.ContentBlock{&types.ContentBlockMemberText{Value: prompt}},
	}}
	for turn := 0; turn < e.maxTurns; turn++ {
		output, err := e.client.Converse(ctx, &bedrockruntime.ConverseInput{
			ModelId:         aws.String(e.modelID),
			System:          []types.SystemContentBlock{&types.SystemContentBlockMemberText{Value: system}},
			Messages:        messages,
			ToolConfig:      toolConfig,
			InferenceConfig: &types.InferenceConfiguration{MaxTokens: aws.Int32(2000)},
		})
		if err != nil {
			return "", fmt.Errorf("bedrock converse: %w", err)
		}
		message, ok := output.Output.(*types.ConverseOutputMemberMessage)
		if !ok {
			return "", fmt.Errorf("unexpected bedrock output type %T", output.Output)
		}
		messages = append(messages, message.Value)
		if output.StopReason != types.StopReasonToolUse {
			return collectText(message.Value), nil
		}
		results := make([]types.ContentBlock, 0, len(message.Value.Content))
		for _, block := range message.Value.Content {
			use, isUse := block.(*types.ContentBlockMemberToolUse)
			if !isUse {
				continue
			}
			results = append(results, e.runTool(ctx, use.Value))
		}
		messages = append(messages, types.Message{Role: types.ConversationRoleUser, Content: results})
	}
	return "", fmt.Errorf("investigation exceeded %d turns", e.maxTurns)
}

func (e *Engine) runTool(ctx context.Context, use types.ToolUseBlock) types.ContentBlock {
	name := aws.ToString(use.Name)
	input, err := use.Input.MarshalSmithyDocument()
	text, status := "", types.ToolResultStatusSuccess
	if err != nil {
		text, status = fmt.Sprintf("invalid tool input: %v", err), types.ToolResultStatusError
	} else if tool := e.findTool(name); tool == nil {
		text, status = fmt.Sprintf("unknown tool %s", name), types.ToolResultStatusError
	} else {
		log.Printf("tool=%s input=%s", name, string(input))
		text, err = tool.Run(ctx, input)
		if err != nil {
			text, status = err.Error(), types.ToolResultStatusError
		}
	}
	return &types.ContentBlockMemberToolResult{Value: types.ToolResultBlock{
		ToolUseId: use.ToolUseId,
		Content:   []types.ToolResultContentBlock{&types.ToolResultContentBlockMemberText{Value: text}},
		Status:    status,
	}}
}

func (e *Engine) findTool(name string) *Tool {
	for i := range e.tools {
		if e.tools[i].Name == name {
			return &e.tools[i]
		}
	}
	return nil
}

func collectText(message types.Message) string {
	parts := make([]string, 0, len(message.Content))
	for _, block := range message.Content {
		if text, ok := block.(*types.ContentBlockMemberText); ok {
			parts = append(parts, text.Value)
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}
