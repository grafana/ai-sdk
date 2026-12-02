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
	BaseURL       string       `json:"baseURL"`
	Token         string       `json:"token"`
	Model         string       `json:"model"`
	Prompt        string       `json:"prompt"`
	Scenario      chatScenario `json:"scenario"`
	Driver        sdkDriver    `json:"driver"`
	BackendKey    string       `json:"backendKey"`
	HostOrigin    string       `json:"hostOrigin"`
	DisconnectURL string       `json:"disconnectURL"`
	CatalogKey    string       `json:"catalogKey"`
}

type sdkDriver string

const (
	driverOpenAIGo    sdkDriver = "openai-go"
	driverAnthropicGo sdkDriver = "anthropic-go"
)

type capture struct {
	Text      string   `json:"text"`
	Finishes  []string `json:"finishes"`
	Usage     []int64  `json:"usage"`
	Choices   int      `json:"choices"`
	Completed bool     `json:"completed"`
	Error     string   `json:"error,omitempty"`
}

func streamChat(ctx context.Context, in input) capture {
	client := openai.NewClient(option.WithBaseURL(in.BaseURL), option.WithAPIKey(in.Token), option.WithMaxRetries(0))
	stream := client.Chat.Completions.NewStreaming(ctx, openai.ChatCompletionNewParams{
		Model:         in.Model,
		Messages:      []openai.ChatCompletionMessageParamUnion{openai.UserMessage(in.Prompt)},
		StreamOptions: openai.ChatCompletionStreamOptionsParam{IncludeUsage: openai.Bool(true)},
	})
	result := capture{Finishes: []string{}, Usage: []int64{}}
	var acc openai.ChatCompletionAccumulator
	for stream.Next() {
		chunk := stream.Current()
		acc.AddChunk(chunk)
		if len(chunk.Choices) == 0 {
			result.Usage = append(result.Usage, chunk.Usage.TotalTokens)
		}
		for _, choice := range chunk.Choices {
			if choice.FinishReason != "" {
				result.Finishes = append(result.Finishes, choice.FinishReason)
			}
		}
	}
	result.Choices = len(acc.Choices)
	if result.Choices == 1 {
		result.Text = acc.Choices[0].Message.Content
	}
	if err := stream.Err(); err != nil {
		result.Error = err.Error()
	} else if err := stream.Close(); err != nil {
		result.Error = err.Error()
	} else {
		result.Completed = true
	}
	return result
}

func run() error {
	if len(os.Args) == 4 && os.Args[1] == "catalog-proxy" {
		return runCatalogProxy(os.Args[2], os.Args[3])
	}
	var in input
	if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil {
		return fmt.Errorf("decode driver input: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	switch in.Driver {
	case driverAnthropicGo:
		result, err := messages.Run(ctx, messages.Input{
			BaseURL: in.BaseURL, Token: in.Token, Model: in.Model, Prompt: in.Prompt, Scenario: string(in.Scenario),
		})
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	case "", driverOpenAIGo:
	default:
		return fmt.Errorf("unknown conformance SDK driver %q", in.Driver)
	}
	if in.Scenario == chatTextStreamScenario {
		return json.NewEncoder(os.Stdout).Encode(streamChat(ctx, in))
	}
	switch in.Scenario {
	case chatCancellationScenario, chatCatalogSelfHosted, chatCatalogCloud, chatCloudAccess, chatHostDeadline, chatAuthRouteSafeFailure:
		result, err := runChatPlatform(ctx, in)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	result, err := runChatProtocol(ctx, in)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
