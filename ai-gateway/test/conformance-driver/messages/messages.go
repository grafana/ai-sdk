package messages

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// Input holds synthetic connection details supplied by the inbound runner.
type Input struct {
	BaseURL  string `json:"baseURL"`
	Token    string `json:"token"`
	Model    string `json:"model"`
	Prompt   string `json:"prompt"`
	Scenario string `json:"scenario"`
}

const (
	unaryText    = "messages-unary-text"
	streamText   = "messages-stream-text"
	headerOnly   = "messages-api-key-only"
	streamTools  = "messages-tool-continuation"
	streamError  = "messages-stream-error"
	settings     = "messages-settings"
	crossBackend = "messages-responses-settings"
	refused      = "messages-refused-image"
	maxTrace     = 16 * 1024
)

type block struct {
	Type  string          `json:"type"`
	Text  string          `json:"text,omitempty"`
	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`
}

type message struct {
	Model      string  `json:"model"`
	ID         string  `json:"id"`
	Role       string  `json:"role"`
	StopReason string  `json:"stopReason"`
	Usage      []int64 `json:"usage"`
	Content    []block `json:"content"`
}

type event struct {
	Type  string `json:"type"`
	Index *int64 `json:"index,omitempty"`
	Delta string `json:"delta,omitempty"`
}

type turn struct {
	Message message `json:"message"`
	Events  []event `json:"events"`
}

type sdkFailure struct {
	Kind    string `json:"kind"`
	Type    string `json:"type,omitempty"`
	Message string `json:"message,omitempty"`
}

type request struct {
	Method     string `json:"method"`
	Path       string `json:"path"`
	Credential string `json:"credential"`
	Status     int    `json:"status"`
	Settings   []bool `json:"settings,omitempty"`
}

type capture struct {
	Completed  bool        `json:"completed"`
	Requests   []request   `json:"requests"`
	Turns      []turn      `json:"turns"`
	Failure    *sdkFailure `json:"failure,omitempty"`
	ErrorTrace string      `json:"errorTrace,omitempty"`
}

type observedBody struct {
	io.ReadCloser
	body bytes.Buffer
}

func (b *observedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if b.body.Len()+n > maxTrace {
		return 0, errors.New("messages trace exceeds limit")
	}
	b.body.Write(p[:n])
	return n, err
}

func classify(err error) *sdkFailure {
	var api *anthropic.Error
	if !errors.As(err, &api) {
		return &sdkFailure{Kind: "unexpected"}
	}
	var envelope struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal([]byte(api.RawJSON()), &envelope)
	return &sdkFailure{Kind: "api", Type: envelope.Error.Type, Message: envelope.Error.Message}
}

func project(msg anthropic.Message) message {
	out := message{
		Model: string(msg.Model), ID: msg.ID, Role: string(msg.Role), StopReason: string(msg.StopReason),
		Usage:   []int64{msg.Usage.InputTokens, msg.Usage.OutputTokens, msg.Usage.CacheReadInputTokens, msg.Usage.CacheCreationInputTokens},
		Content: make([]block, 0, len(msg.Content)),
	}
	for _, cb := range msg.Content {
		out.Content = append(out.Content, block{Type: cb.Type, Text: cb.Text, ID: cb.ID, Name: cb.Name, Input: cb.Input})
	}
	return out
}

func authKind(h http.Header, token string) string {
	auth, key := h.Values("Authorization"), h.Values("X-Api-Key")
	switch {
	case len(auth) == 1 && auth[0] == "Bearer "+token && len(key) == 0:
		return "bearer"
	case len(auth) == 0 && len(key) == 1 && key[0] == token:
		return "x-api-key"
	default:
		return "unexpected"
	}
}

// Run executes a Messages scenario using the pinned official SDK.
func Run(ctx context.Context, in Input) (any, error) {
	base, err := url.Parse(in.BaseURL)
	if err != nil || base.Scheme != "http" || base.Hostname() != "127.0.0.1" ||
		base.Port() == "" || in.Token == "" {
		return nil, errors.New("messages driver requires a loopback URL and synthetic token")
	}
	out := capture{Requests: []request{}, Turns: []turn{}}
	var body *observedBody
	opts := []option.RequestOption{
		option.WithoutEnvironmentDefaults(),
		option.WithBaseURL(in.BaseURL),
		option.WithAuthToken(in.Token),
		option.WithMaxRetries(0),
		option.WithHTTPClient(&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}),
		option.WithMiddleware(func(r *http.Request, next option.MiddlewareNext) (*http.Response, error) {
			c := request{Method: r.Method, Path: r.URL.Path, Credential: authKind(r.Header, in.Token)}
			if in.Scenario == settings || in.Scenario == crossBackend {
				seen, err := observeSettings(r)
				if err != nil {
					return nil, err
				}
				c.Settings = seen
			}
			resp, err := next(r)
			if resp != nil {
				c.Status = resp.StatusCode
				if in.Scenario == streamError {
					body = &observedBody{ReadCloser: resp.Body}
					resp.Body = body
				}
			}
			out.Requests = append(out.Requests, c)
			return resp, err
		}),
	}
	if in.Scenario == headerOnly {
		opts = append(opts, option.WithHeaderDel("Authorization"), option.WithHeader("X-Api-Key", in.Token))
	}
	client := anthropic.NewClient(opts...)
	params := anthropic.MessageNewParams{
		Model: in.Model, MaxTokens: 128,
		Messages: []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(in.Prompt))},
	}

	stream := func() (anthropic.Message, error) {
		s := client.Messages.NewStreaming(ctx, params)
		var msg anthropic.Message
		events := []event{}
		for s.Next() {
			e := s.Current()
			seen := event{Type: e.Type}
			switch e.Type {
			case "content_block_start", "content_block_stop", "content_block_delta":
				seen.Index = &e.Index
			}
			switch e.Delta.Type {
			case "text_delta":
				seen.Delta = e.Delta.Text
			case "input_json_delta":
				seen.Delta = e.Delta.PartialJSON
			}
			events = append(events, seen)
			if err := msg.Accumulate(e); err != nil {
				_ = s.Close()
				return msg, errors.New("messages SDK failed to accumulate event")
			}
		}
		out.Turns = append(out.Turns, turn{Message: project(msg), Events: events})
		if body != nil {
			if _, err := io.Copy(io.Discard, body); err != nil {
				_ = s.Close()
				return msg, errors.New("messages error stream trace could not reach EOF")
			}
			out.ErrorTrace = body.body.String()
		}
		streamErr, closeErr := s.Err(), s.Close()
		if streamErr != nil {
			out.Failure = classify(streamErr)
		}
		return msg, closeErr
	}
	switch in.Scenario {
	case streamText, streamError, streamTools:
		if in.Scenario == streamTools {
			params.Tools = []anthropic.ToolUnionParam{
				{OfTool: &anthropic.ToolParam{Name: "lookup", InputSchema: anthropic.ToolInputSchemaParam{
					Properties: map[string]any{"city": map[string]string{"type": "string"}},
					Required:   []string{"city"},
				}}},
			}
		}
		msg, err := stream()
		if err != nil {
			return nil, err
		}
		if in.Scenario == streamTools && out.Failure == nil {
			var calls, results []anthropic.ContentBlockParamUnion
			for _, cb := range msg.Content {
				if cb.Type != "tool_use" {
					continue
				}
				calls = append(calls, anthropic.NewToolUseBlock(cb.ID, cb.Input, cb.Name))
				results = append(results, anthropic.NewToolResultBlock(cb.ID, "result for "+cb.ID, false))
			}
			if msg.StopReason == anthropic.StopReasonToolUse && len(results) == 2 {
				params.Messages = append(params.Messages, anthropic.NewAssistantMessage(calls...), anthropic.NewUserMessage(results...))
				if _, err := stream(); err != nil {
					return nil, err
				}
			}
		}
	case unaryText, headerOnly, settings, crossBackend, refused:
		var requestOpts []option.RequestOption
		switch in.Scenario {
		case settings, crossBackend:
			requestOpts = settingsOptions()
		case refused:
			params.Messages = []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewImageBlockBase64("image/png", "AA=="))}
		}
		msg, err := client.Messages.New(ctx, params, requestOpts...)
		if err != nil {
			out.Failure = classify(err)
		} else {
			out.Turns = append(out.Turns, turn{Message: project(*msg), Events: []event{}})
		}
	default:
		return nil, fmt.Errorf("unknown messages scenario %q", in.Scenario)
	}
	out.Completed = out.Failure == nil
	return out, nil
}

func observeSettings(req *http.Request) ([]bool, error) {
	if req.GetBody == nil {
		return nil, errors.New("messages settings request has no observable body")
	}
	reader, err := req.GetBody()
	if err != nil {
		return nil, fmt.Errorf("copy messages settings request: %w", err)
	}
	type cache struct {
		Control struct{ Type string } `json:"cache_control"`
	}
	var sent struct {
		cache
		Thinking struct{ Type string }
		System   []cache
		Tools    []cache
		Choice   struct {
			DisableParallel bool `json:"disable_parallel_tool_use"`
		} `json:"tool_choice"`
		Output struct{ Effort string } `json:"output_config"`
	}
	decodeErr := json.NewDecoder(reader).Decode(&sent)
	if err := errors.Join(decodeErr, reader.Close()); err != nil {
		return nil, fmt.Errorf("read outgoing messages settings request: %w", err)
	}
	return []bool{sent.Thinking.Type == "adaptive", sent.Control.Type == "ephemeral",
		len(sent.System) == 1 && sent.System[0].Control.Type == "ephemeral",
		len(sent.Tools) == 1 && sent.Tools[0].Control.Type == "ephemeral",
		sent.Choice.DisableParallel, sent.Output.Effort == "high"}, nil
}

func settingsOptions() []option.RequestOption {
	return []option.RequestOption{
		option.WithJSONSet("tools", json.RawMessage(`[{"name":"lookup","input_schema":{"type":"object","properties":{}},"cache_control":{"type":"ephemeral"}}]`)),
		option.WithJSONSet("system", json.RawMessage(`[{"type":"text","text":"guide","cache_control":{"type":"ephemeral"}}]`)),
		option.WithJSONSet("tool_choice", json.RawMessage(`{"type":"auto","disable_parallel_tool_use":true}`)),
		option.WithJSONSet("thinking", json.RawMessage(`{"type":"adaptive"}`)),
		option.WithJSONSet("cache_control", json.RawMessage(`{"type":"ephemeral"}`)),
		option.WithJSONSet("output_config", json.RawMessage(`{"effort":"high"}`)),
	}
}
