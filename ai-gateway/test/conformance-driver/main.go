package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/test/conformance-driver/messages"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
)

type input struct {
	BaseURL string                         `json:"baseURL"`
	Token   string                         `json:"token"`
	Request openai.ChatCompletionNewParams `json:"request"`
}

type toolCapture struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type choiceCapture struct {
	Index int64         `json:"index"`
	Text  string        `json:"text"`
	Tools []toolCapture `json:"tools"`
}

type finishCapture struct {
	Index  int64  `json:"index"`
	Reason string `json:"reason"`
}

type usageCapture struct {
	Prompt     int64 `json:"prompt"`
	Completion int64 `json:"completion"`
	Total      int64 `json:"total"`
}

type capture struct {
	ID        string          `json:"id"`
	Model     string          `json:"model"`
	Created   int64           `json:"created"`
	Choices   []choiceCapture `json:"choices"`
	Finishes  []finishCapture `json:"finishes"`
	Usage     []usageCapture  `json:"usage"`
	Completed bool            `json:"completed"`
	Error     string          `json:"error,omitempty"`
}

func streamChat(ctx context.Context, in input) capture {
	client := openai.NewClient(option.WithBaseURL(in.BaseURL), option.WithAPIKey(in.Token), option.WithMaxRetries(0))
	stream := client.Chat.Completions.NewStreaming(ctx, in.Request)
	result := capture{Choices: []choiceCapture{}, Finishes: []finishCapture{}, Usage: []usageCapture{}}
	var acc openai.ChatCompletionAccumulator
	for stream.Next() {
		chunk := stream.Current()
		if result.ID == "" {
			result.ID, result.Model, result.Created = chunk.ID, chunk.Model, chunk.Created
		}
		if result.ID != chunk.ID || result.Model != chunk.Model || result.Created != chunk.Created || !acc.AddChunk(chunk) {
			result.Error = "Chat response identity changed or could not be assembled"
			break
		}
		if chunk.JSON.Usage.Valid() {
			if len(chunk.Choices) != 0 || len(result.Finishes) == 0 {
				result.Error = "Chat usage must follow the terminal choice"
				break
			}
			result.Usage = append(result.Usage, usageCapture{chunk.Usage.PromptTokens, chunk.Usage.CompletionTokens, chunk.Usage.TotalTokens})
		}
		for _, choice := range chunk.Choices {
			if choice.FinishReason != "" {
				result.Finishes = append(result.Finishes, finishCapture{choice.Index, choice.FinishReason})
			}
		}
	}
	for _, choice := range acc.Choices {
		tools := make([]toolCapture, 0, len(choice.Message.ToolCalls))
		for _, call := range choice.Message.ToolCalls {
			tools = append(tools, toolCapture{call.ID, call.Function.Name, call.Function.Arguments})
		}
		result.Choices = append(result.Choices, choiceCapture{choice.Index, choice.Message.Content, tools})
	}
	if err := stream.Err(); err != nil {
		result.Error = err.Error()
	}
	if err := stream.Close(); err != nil && result.Error == "" {
		result.Error = err.Error()
	}
	result.Completed = result.Error == ""
	return result
}

func run() error {
	var in input
	if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil {
		return fmt.Errorf("decode driver input: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return json.NewEncoder(os.Stdout).Encode(streamChat(ctx, in))
}

func runMessages() error {
	var in messages.Input
	if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil {
		return fmt.Errorf("decode Messages driver input: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := messages.Run(ctx, in)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}

func main() {
	start := run
	if len(os.Args) == 2 && os.Args[1] == "messages" {
		start = runMessages
	}
	if err := start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
