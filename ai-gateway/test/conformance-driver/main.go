package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/test/conformance-driver/messages"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/param"
)

type input struct {
	BaseURL          string          `json:"baseURL"`
	Token            string          `json:"token"`
	Request          json.RawMessage `json:"request"`
	ReportFirstEvent bool            `json:"reportFirstEvent"`
	CaptureWire      bool            `json:"captureWire"`
	VerbatimHistory  bool            `json:"verbatimHistory"`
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

const chatWireLimit = 128*1024 + 1

type chatWire struct {
	Status      int    `json:"status"`
	ContentType string `json:"contentType"`
	Body        []byte `json:"body"`
}

func (w *chatWire) observe(r *http.Request, next option.MiddlewareNext) (*http.Response, error) {
	resp, err := next(r)
	if resp != nil {
		w.Status, w.ContentType = resp.StatusCode, resp.Header.Get("Content-Type")
		resp.Body = &observedChatBody{ReadCloser: resp.Body, wire: w}
	}
	return resp, err
}

type observedChatBody struct {
	io.ReadCloser
	wire *chatWire
}

func (b *observedChatBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.wire.Body = append(b.wire.Body, p[:min(n, chatWireLimit-len(b.wire.Body))]...)
	return n, err
}

func (b *observedChatBody) Close() error {
	_, err := io.Copy(io.Discard, io.LimitReader(b, int64(chatWireLimit-len(b.wire.Body))))
	return errors.Join(err, b.ReadCloser.Close())
}

type sdkCapture struct {
	Result any               `json:"result,omitempty"`
	Events []json.RawMessage `json:"events"`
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
	SDK       sdkCapture      `json:"sdk"`
	Wire      *chatWire       `json:"wire,omitempty"`
}

func emptyCapture() capture {
	return capture{Choices: []choiceCapture{}, Finishes: []finishCapture{}, Usage: []usageCapture{}, SDK: sdkCapture{Events: []json.RawMessage{}}}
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
	result.SDK.Result = json.RawMessage(response.RawJSON())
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
		result.SDK.Events = append(result.SDK.Events, json.RawMessage(chunk.RawJSON()))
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
	if result.Completed {
		result.SDK.Result = acc.ChatCompletion
	}
	return result
}

func run() error {
	var in input
	if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil {
		return fmt.Errorf("decode driver input: %w", err)
	}
	var params openai.ChatCompletionNewParams
	if in.VerbatimHistory {
		param.SetJSON(in.Request, &params)
	} else if err := json.Unmarshal(in.Request, &params); err != nil {
		return fmt.Errorf("decode Chat request: %w", err)
	}
	var mode chatRequestMode
	if err := json.Unmarshal(in.Request, &mode); err != nil {
		return fmt.Errorf("decode Chat request mode: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	options := []option.RequestOption{option.WithBaseURL(in.BaseURL), option.WithAPIKey(in.Token), option.WithMaxRetries(0)}
	var wire *chatWire
	if in.CaptureWire {
		wire = &chatWire{Body: []byte{}}
		options = append(options, option.WithMiddleware(wire.observe))
	}
	client := openai.NewClient(options...)
	var result capture
	switch stream := string(mode.Stream); stream {
	case "true":
		var streamOptions []option.RequestOption
		if !in.VerbatimHistory {
			streamOptions = mode.streamOptions()
		}
		result = streamChat(ctx, client, params, firstEventReporter(in.ReportFirstEvent), streamOptions...)
	case "", "false":
		result = unaryChat(ctx, client, params, stream == "false")
	default:
		return fmt.Errorf("invalid Chat request stream option: %q", stream)
	}
	result.Wire = wire
	return json.NewEncoder(os.Stdout).Encode(result)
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
