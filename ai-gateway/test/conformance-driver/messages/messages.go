package messages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/anthropics/anthropic-sdk-go/v2/packages/param"
)

// Input supplies one fixture-derived request to the official SDK.
type Input struct {
	BaseURL      string          `json:"baseURL"`
	Token        string          `json:"token"`
	Request      json.RawMessage `json:"request"`
	OnFirstEvent func()          `json:"-"`
}

const (
	apiVersion          = "2023-06-01"
	structuredToolsBeta = "structured-outputs-2025-11-13"
)

type block struct {
	Type  string          `json:"type"`
	Text  string          `json:"text,omitempty"`
	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`
}

type message struct {
	Model        string  `json:"model"`
	ID           string  `json:"id"`
	Role         string  `json:"role"`
	StopReason   string  `json:"stopReason"`
	StopSequence *string `json:"stopSequence"`
	Usage        []int64 `json:"usage"`
	Content      []block `json:"content"`
}

type event struct {
	Type           string     `json:"type"`
	Index          *int64     `json:"index,omitempty"`
	Delta          string     `json:"delta,omitempty"`
	ToolStart      *toolStart `json:"toolStart,omitempty"`
	InputJSONDelta *string    `json:"inputJSONDelta,omitempty"`
}

type toolStart struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Input any    `json:"input"`
}

type failure struct {
	Kind    string `json:"kind"`
	Type    string `json:"type,omitempty"`
	Message string `json:"message,omitempty"`
}

type exchange struct {
	Method     string `json:"method"`
	Path       string `json:"path"`
	Credential string `json:"credential"`
	Status     int    `json:"status"`
	Model      string `json:"model"`
}

type sdkCapture struct {
	Result json.RawMessage   `json:"result,omitempty"`
	Events []json.RawMessage `json:"events"`
}

type capture struct {
	Completed bool       `json:"completed"`
	Requests  []exchange `json:"requests"`
	Message   *message   `json:"message,omitempty"`
	Events    []event    `json:"events"`
	Error     *failure   `json:"error,omitempty"`
	SDK       sdkCapture `json:"sdk"`
}

func classify(err error) *failure {
	var api *anthropic.Error
	if !errors.As(err, &api) {
		return &failure{Kind: "unexpected"}
	}
	var envelope struct {
		Error failure `json:"error"`
	}
	_ = json.Unmarshal([]byte(api.RawJSON()), &envelope)
	envelope.Error.Kind = "api"
	return &envelope.Error
}

func project(msg anthropic.Message) *message {
	out := &message{
		Model: string(msg.Model), ID: msg.ID, Role: string(msg.Role), StopReason: string(msg.StopReason),
		Usage:   []int64{msg.Usage.InputTokens, msg.Usage.OutputTokens, msg.Usage.CacheReadInputTokens, msg.Usage.CacheCreationInputTokens},
		Content: make([]block, 0, len(msg.Content)),
	}
	if msg.StopSequence != "" {
		out.StopSequence = &msg.StopSequence
	}
	for _, cb := range msg.Content {
		out.Content = append(out.Content, block{Type: cb.Type, Text: cb.Text, ID: cb.ID, Name: cb.Name, Input: cb.Input})
	}
	return out
}

func observe(r *http.Request, base *url.URL, token string, toolBeta bool) (exchange, error) {
	seen := exchange{Method: r.Method, Path: r.URL.Path, Credential: "unexpected"}
	if r.URL.Scheme != base.Scheme || r.URL.Host != base.Host || r.URL.RawQuery != "" ||
		r.URL.Path != strings.TrimSuffix(base.Path, "/")+"/v1/messages" || r.Method != http.MethodPost {
		return seen, errors.New("unexpected Messages SDK request route")
	}
	if auth := r.Header.Values("Authorization"); len(auth) != 1 || auth[0] != "Bearer "+token || len(r.Header.Values("X-Api-Key")) != 0 {
		return seen, errors.New("unexpected Messages SDK authorization")
	}
	seen.Credential = "bearer"
	if version := r.Header.Values("Anthropic-Version"); len(version) != 1 || version[0] != apiVersion {
		return seen, errors.New("unexpected Messages SDK API version")
	}
	beta := r.Header.Values("Anthropic-Beta")
	if (toolBeta && (len(beta) != 1 || beta[0] != structuredToolsBeta)) || (!toolBeta && len(beta) != 0) {
		return seen, errors.New("unexpected Messages SDK beta header")
	}
	if r.GetBody == nil {
		return seen, errors.New("messages request has no observable body")
	}
	reader, err := r.GetBody()
	if err != nil {
		return seen, fmt.Errorf("copy messages request: %w", err)
	}
	var body struct{ Model string }
	decodeErr := json.NewDecoder(reader).Decode(&body)
	if err := errors.Join(decodeErr, reader.Close()); err != nil {
		return seen, fmt.Errorf("read messages request: %w", err)
	}
	seen.Model = body.Model
	return seen, nil
}

// Run sends a fixture-derived Messages request and records only SDK observations.
func Run(ctx context.Context, in Input) (any, error) {
	base, err := url.Parse(in.BaseURL)
	if err != nil || base.Scheme != "http" || base.Hostname() != "127.0.0.1" || base.Port() == "" || base.User != nil || strings.ContainsAny(in.BaseURL, "?#") || strings.TrimSpace(in.Token) == "" {
		return nil, errors.New("messages driver requires a loopback URL and synthetic token")
	}
	var request struct {
		Model     string
		MaxTokens int64 `json:"max_tokens"`
		Stream    bool
		Tools     []json.RawMessage
	}
	if err := json.Unmarshal(in.Request, &request); err != nil {
		return nil, fmt.Errorf("decode fixture Messages request: %w", err)
	}
	if request.Model == "" || request.MaxTokens <= 0 {
		return nil, errors.New("fixture Messages request requires model and max_tokens")
	}
	params := anthropic.MessageNewParams{Model: request.Model, MaxTokens: request.MaxTokens}
	param.SetJSON(in.Request, &params)
	out := capture{Requests: []exchange{}, Events: []event{}, SDK: sdkCapture{Events: []json.RawMessage{}}}
	transport := &http.Transport{}
	defer transport.CloseIdleConnections()
	toolBeta := len(request.Tools) > 0
	options := []option.RequestOption{
		option.WithoutEnvironmentDefaults(), option.WithBaseURL(in.BaseURL), option.WithAuthToken(in.Token), option.WithMaxRetries(0),
		option.WithHeader("Anthropic-Version", apiVersion),
		option.WithHTTPClient(&http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}),
		option.WithMiddleware(func(r *http.Request, next option.MiddlewareNext) (*http.Response, error) {
			seen, err := observe(r, base, in.Token, toolBeta)
			if err != nil {
				return nil, err
			}
			resp, err := next(r)
			if resp != nil {
				seen.Status = resp.StatusCode
			}
			out.Requests = append(out.Requests, seen)
			return resp, err
		}),
	}
	if toolBeta {
		options = append(options, option.WithHeader("Anthropic-Beta", structuredToolsBeta))
	}
	client := anthropic.NewClient(options...)
	if !request.Stream {
		msg, err := client.Messages.New(ctx, params)
		if err != nil {
			out.Error = classify(err)
		} else {
			out.Completed = true
			out.Message = project(*msg)
			out.SDK.Result = json.RawMessage(msg.RawJSON())
		}
		return out, nil
	}

	stream := client.Messages.NewStreaming(ctx, params)
	var msg anthropic.Message
	stops := 0
	for stream.Next() {
		if in.OnFirstEvent != nil {
			in.OnFirstEvent()
			in.OnFirstEvent = nil
		}
		e := stream.Current()
		out.SDK.Events = append(out.SDK.Events, json.RawMessage(e.RawJSON()))
		seen := event{Type: e.Type}
		switch e.Type {
		case "content_block_start":
			seen.Index = &e.Index
			if e.ContentBlock.Type == "tool_use" {
				seen.ToolStart = &toolStart{ID: e.ContentBlock.ID, Name: e.ContentBlock.Name, Input: e.ContentBlock.Input}
			}
		case "content_block_stop", "content_block_delta":
			seen.Index = &e.Index
		case "message_stop":
			stops++
		}
		switch e.Delta.Type {
		case "text_delta":
			seen.Delta = e.Delta.Text
		case "input_json_delta":
			seen.InputJSONDelta = &e.Delta.PartialJSON
		}
		out.Events = append(out.Events, seen)
		if err := msg.Accumulate(e); err != nil {
			return nil, errors.Join(fmt.Errorf("accumulate Messages SDK event: %w", err), stream.Close())
		}
	}
	if err := stream.Err(); err != nil {
		out.Error = classify(err)
	}
	if err := stream.Close(); err != nil {
		return nil, fmt.Errorf("close Messages SDK stream: %w", err)
	}
	if msg.ID != "" {
		out.Message = project(msg)
		out.SDK.Result = json.RawMessage(msg.RawJSON())
	}
	out.Completed = out.Error == nil && stops == 1
	return out, nil
}
