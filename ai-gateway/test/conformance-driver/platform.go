package main

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/test/nativeproxy"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
)

const (
	chatCancellationScenario chatScenario = "chat-cancellation"
	chatCatalogSelfHosted    chatScenario = "chat-catalog-self-hosted"
	chatCatalogCloud         chatScenario = "chat-catalog-cloud"
	chatCloudAccess          chatScenario = "chat-cloud-access"
	chatHostDeadline         chatScenario = "chat-host-deadline"
	chatAuthRouteSafeFailure chatScenario = "chat-auth-route-safe-failure"
	privateFailureMarker                  = "private-upstream-secret"
)

type platformCapture struct {
	Completed             bool       `json:"completed"`
	Turns                 []chatTurn `json:"turns"`
	FirstText             string     `json:"firstText,omitempty"`
	HeldBeforeAbort       bool       `json:"heldBeforeAbort,omitempty"`
	Aborted               bool       `json:"aborted,omitempty"`
	Disconnected          bool       `json:"disconnected,omitempty"`
	DeadlineError         bool       `json:"deadlineError,omitempty"`
	ContextLive           bool       `json:"contextLive,omitempty"`
	ElapsedMS             int64      `json:"elapsedMs,omitempty"`
	SaveStatus            int        `json:"saveStatus,omitempty"`
	MintStatus            int        `json:"mintStatus,omitempty"`
	Probes                []rawProbe `json:"probes,omitempty"`
	AttemptsBeforeAllowed *int       `json:"attemptsBeforeAllowed,omitempty"`
}

type rawProbe struct {
	Status  int  `json:"status"`
	Private bool `json:"private"`
}

func runChatPlatform(ctx context.Context, in input) (platformCapture, error) {
	result := platformCapture{Turns: []chatTurn{}}
	newClient := func(base, token string, options ...option.RequestOption) openai.Client {
		return openai.NewClient(append([]option.RequestOption{option.WithBaseURL(base), option.WithAPIKey(token), option.WithMaxRetries(0)}, options...)...)
	}
	client := newClient(in.BaseURL, in.Token)
	params := openai.ChatCompletionNewParams{Model: in.Model, Messages: []openai.ChatCompletionMessageParamUnion{openai.UserMessage(in.Prompt)}}
	switch in.Scenario {
	case chatCancellationScenario:
		streamCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		cursor := client.Chat.Completions.NewStreaming(streamCtx, params)
		for cursor.Next() && result.FirstText == "" {
			for _, choice := range cursor.Current().Choices {
				result.FirstText += choice.Delta.Content
			}
			if result.FirstText != "" {
				status, _, err := platformHTTP(streamCtx, http.MethodHead, in.DisconnectURL, "", nil)
				result.HeldBeforeAbort = err == nil && status == http.StatusNoContent
				result.Aborted = streamCtx.Err() == nil
				cancel()
				break
			}
		}
		_ = cursor.Close()
		if result.Aborted {
			result.Disconnected = observeDisconnect(ctx, in.DisconnectURL)
		}
	case chatHostDeadline:
		started := time.Now()
		response, err := client.Chat.Completions.New(ctx, params)
		result.ContextLive = ctx.Err() == nil
		result.ElapsedMS = time.Since(started).Milliseconds()
		result.DeadlineError = err != nil
		result.Turns = append(result.Turns, platformUnary(response, err, privateFailureMarker))
		result.Disconnected = observeDisconnect(ctx, in.DisconnectURL)
	case chatAuthRouteSafeFailure:
		bad := newClient(in.BaseURL, "invalid")
		response, err := bad.Chat.Completions.New(ctx, params)
		result.Turns = append(result.Turns, platformUnary(response, err, privateFailureMarker))
		missing := params
		missing.Model = "missing"
		response, err = client.Chat.Completions.New(ctx, missing)
		result.Turns = append(result.Turns, platformUnary(response, err, privateFailureMarker))
		for _, token := range []string{"", in.Token} {
			for _, path := range []string{"models", "chat/completions"} {
				status, body, err := platformHTTP(ctx, http.MethodGet, in.BaseURL+path, token, nil)
				if err != nil {
					return result, err
				}
				result.Probes = append(result.Probes, rawProbe{status, strings.Contains(string(body), "private")})
			}
		}
		result.AttemptsBeforeAllowed, err = observeAttempts(ctx, in.AttemptsURL)
		if err != nil {
			return result, err
		}
		response, err = client.Chat.Completions.New(ctx, params)
		result.Turns = append(result.Turns, platformUnary(response, err, privateFailureMarker))
	case chatCloudAccess:
		response, err := client.Chat.Completions.New(ctx, params)
		result.Turns = append(result.Turns, platformUnary(response, err, in.BackendKey))
		result.AttemptsBeforeAllowed, err = observeAttempts(ctx, in.AttemptsURL)
		if err != nil {
			return result, err
		}
		status, body, err := platformHTTP(ctx, http.MethodPost, in.HostOrigin+"/platformhost/credentials", "", strings.NewReader(`{"kind":"service","service":"integration"}`))
		if err != nil {
			return result, err
		}
		result.MintStatus = status
		var credential struct{ Token string }
		if status == http.StatusOK {
			if err := json.Unmarshal(body, &credential); err != nil || credential.Token == "" {
				return result, errors.New("host did not mint an internal service credential")
			}
			internal := newClient(in.BaseURL, "unused", option.WithHeaderDel("Authorization"), option.WithHeader("X-Access-Token", credential.Token))
			response, err := internal.Chat.Completions.New(ctx, params)
			result.Turns = append(result.Turns, platformUnary(response, err, in.BackendKey))
		}
	case chatCatalogSelfHosted, chatCatalogCloud:
		return runCatalog(ctx, in, client, params)
	default:
		return result, fmt.Errorf("unknown Chat platform scenario %s", in.Scenario)
	}
	result.Completed = true
	return result, nil
}

func runCatalog(ctx context.Context, in input, namespace openai.Client, params openai.ChatCompletionNewParams) (platformCapture, error) {
	result := platformCapture{Turns: []chatTurn{}}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	base := strings.TrimSuffix(in.BaseURL, "/v1/") + "/modelcatalogs"
	body := `{"metadata":{"name":"team"},"spec":{"providers":{"team":{"type":"openai"}},"models":{"team-chat":{"name":"Team Chat","aliases":["chat"],"primary":{"provider":"team","model":"gpt-4o"}}}},"secure":{"team":{"create":` + fmt.Sprintf("%q", in.CatalogKey) + `}}}`
	status, _, err := platformHTTP(ctx, http.MethodPost, base, in.Token, strings.NewReader(body))
	if err != nil {
		return result, err
	}
	result.SaveStatus = status
	if status != http.StatusCreated {
		result.Completed = true
		return result, nil
	}
	client := openai.NewClient(option.WithBaseURL(base+"/team/v1/"), option.WithAPIKey(in.Token), option.WithMaxRetries(0))
	params.MaxCompletionTokens = openai.Int(32)
	response, err := client.Chat.Completions.New(ctx, params)
	result.Turns = append(result.Turns, platformUnary(response, err, in.CatalogKey))
	params.StreamOptions.IncludeUsage = openai.Bool(true)
	cursor := client.Chat.Completions.NewStreaming(ctx, params)
	turn := chatTurn{Finishes: []string{}, Usage: []int64{}, Chunks: []chatIdentity{}, Private: new(bool)}
	for cursor.Next() {
		chunk := cursor.Current()
		*turn.Private = *turn.Private || strings.Contains(chunk.RawJSON(), in.CatalogKey)
		turn.Chunks = append(turn.Chunks, chatIdentity{Model: chunk.Model})
		if len(chunk.Choices) == 0 {
			turn.Usage = append(turn.Usage, chunk.Usage.TotalTokens)
		} else {
			turn.Choices = max(turn.Choices, len(chunk.Choices))
			for _, choice := range chunk.Choices {
				turn.Text += choice.Delta.Content
				if choice.FinishReason != "" {
					turn.Finishes = append(turn.Finishes, choice.FinishReason)
				}
			}
		}
	}
	if err := errors.Join(cursor.Err(), cursor.Close()); err != nil {
		turn.setError(err)
	}
	result.Turns = append(result.Turns, turn)
	params.StreamOptions = openai.ChatCompletionStreamOptionsParam{}
	response, err = namespace.Chat.Completions.New(ctx, params)
	result.Turns = append(result.Turns, platformUnary(response, err, in.CatalogKey))
	result.Completed = true
	return result, nil
}

func platformUnary(response *openai.ChatCompletion, err error, marker string) chatTurn {
	turn := chatTurn{Private: new(bool)}
	if err != nil {
		turn.setError(err)
		*turn.Private = strings.Contains(err.Error(), marker)
		return turn
	}
	*turn.Private = strings.Contains(response.RawJSON(), marker)
	turn.Model, turn.Choices = response.Model, len(response.Choices)
	if len(response.Choices) == 1 {
		turn.Text = response.Choices[0].Message.Content
	}
	return turn
}

var platformProbeClient = http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func platformHTTP(ctx context.Context, method, address, token string, body io.Reader) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return 0, nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := platformProbeClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	payload, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	return res.StatusCode, payload, errors.Join(err, res.Body.Close())
}

func observeAttempts(ctx context.Context, address string) (*int, error) {
	status, body, err := platformHTTP(ctx, http.MethodGet, address, "", nil)
	if err != nil {
		return nil, err
	}
	var count *int
	if status != http.StatusOK || json.Unmarshal(body, &count) != nil || count == nil {
		return nil, errors.New("native fixture did not report attempt count")
	}
	return count, nil
}

func observeDisconnect(ctx context.Context, address string) bool {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	status, _, err := platformHTTP(ctx, http.MethodGet, address, "", nil)
	return err == nil && status == http.StatusNoContent
}

func runCatalogProxy(origin, ca string) error {
	target, err := url.Parse(origin)
	if err != nil || target.Scheme != "http" || target.Hostname() != "127.0.0.1" {
		return errors.New("catalog proxy requires a loopback HTTP fixture")
	}
	proxy, err := nativeproxy.Start("api.openai.com:443", httputil.NewSingleHostReverseProxy(target))
	if err != nil {
		return err
	}
	defer proxy.Close()
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: proxy.Certificate.Leaf.Raw}), 0600); err != nil {
		return err
	}
	if err := json.NewEncoder(os.Stdout).Encode(proxy.URL); err != nil {
		return err
	}
	_, err = io.Copy(io.Discard, os.Stdin)
	return err
}
