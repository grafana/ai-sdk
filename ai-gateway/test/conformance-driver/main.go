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
	BaseURL          string          `json:"baseURL"`
	Token            string          `json:"token"`
	Request          json.RawMessage `json:"request"`
	ReportFirstEvent bool            `json:"reportFirstEvent"`
}

type chatRequestMode struct {
	Stream   json.RawMessage `json:"stream"`
	Messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
}

func (mode chatRequestMode) streamOptions() []option.RequestOption {
	var options []option.RequestOption
	for i, message := range mode.Messages {
		if message.Role == "assistant" && string(message.Content) == "null" {
			options = append(options, option.WithJSONSet(fmt.Sprintf("messages.%d.content", i), nil))
		}
	}
	return options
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

func emptyCapture() capture {
	return capture{Choices: []choiceCapture{}, Finishes: []finishCapture{}, Usage: []usageCapture{}}
}

func captureToolChoices(result *capture, response *openai.ChatCompletion) {
	for _, choice := range response.Choices {
		tools := make([]toolCapture, 0, len(choice.Message.ToolCalls))
		for _, call := range choice.Message.ToolCalls {
			tools = append(tools, toolCapture{call.ID, call.Function.Name, call.Function.Arguments})
		}
		result.Choices = append(result.Choices, choiceCapture{choice.Index, choice.Message.Content, tools})
	}
}

func unaryChat(ctx context.Context, client openai.Client, params openai.ChatCompletionNewParams, explicitMode bool) capture {
	result := emptyCapture()
	var options []option.RequestOption
	if explicitMode {
		options = append(options, option.WithJSONSet("stream", false))
	}
	response, err := client.Chat.Completions.New(ctx, params, options...)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	result.ID, result.Model, result.Created = response.ID, response.Model, response.Created
	captureToolChoices(&result, response)
	for _, choice := range response.Choices {
		result.Finishes = append(result.Finishes, finishCapture{choice.Index, choice.FinishReason})
	}
	if response.JSON.Usage.Valid() {
		result.Usage = append(result.Usage, usageCapture{response.Usage.PromptTokens, response.Usage.CompletionTokens, response.Usage.TotalTokens})
	}
	result.Completed = true
	return result
}

func streamChat(ctx context.Context, client openai.Client, params openai.ChatCompletionNewParams, firstEvent func(), options ...option.RequestOption) capture {
	stream := client.Chat.Completions.NewStreaming(ctx, params, options...)
	result := emptyCapture()
	var acc openai.ChatCompletionAccumulator
	for stream.Next() {
		if firstEvent != nil {
			firstEvent()
			firstEvent = nil
		}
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
	captureToolChoices(&result, &acc.ChatCompletion)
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
	var params openai.ChatCompletionNewParams
	if err := json.Unmarshal(in.Request, &params); err != nil {
		return fmt.Errorf("decode Chat request: %w", err)
	}
	var mode chatRequestMode
	if err := json.Unmarshal(in.Request, &mode); err != nil {
		return fmt.Errorf("decode Chat request mode: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client := openai.NewClient(option.WithBaseURL(in.BaseURL), option.WithAPIKey(in.Token), option.WithMaxRetries(0))
	output := json.NewEncoder(os.Stdout)
	switch stream := string(mode.Stream); stream {
	case "true":
		return output.Encode(streamChat(ctx, client, params, firstEventReporter(in.ReportFirstEvent), mode.streamOptions()...))
	case "", "false":
		return output.Encode(unaryChat(ctx, client, params, stream == "false"))
	default:
		return fmt.Errorf("invalid Chat request stream option: %q", stream)
	}
}

func firstEventReporter(enabled bool) func() {
	if !enabled {
		return nil
	}
	return func() { _, _ = fmt.Fprintln(os.Stdout, "sdk-first-stream-event") }
}

func runMessages() error {
	var in struct {
		messages.Input
		ReportFirstEvent bool `json:"reportFirstEvent"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil {
		return fmt.Errorf("decode Messages driver input: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	in.OnFirstEvent = firstEventReporter(in.ReportFirstEvent)
	out, err := messages.Run(ctx, in.Input)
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
