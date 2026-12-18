//go:build !conformance_legacy

package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/responses"
)

type responsesDelta struct {
	Type        string `json:"type"`
	Sequence    int64  `json:"sequence"`
	OutputIndex int64  `json:"outputIndex"`
	ItemID      string `json:"itemID"`
	PartIndex   *int64 `json:"partIndex,omitempty"`
	Value       string `json:"value"`
}

type responsesCall struct {
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type responsesCapture struct {
	Calls       []responsesCall   `json:"calls"`
	Events      []json.RawMessage `json:"events"`
	Interim     []responsesDelta  `json:"interim"`
	Final       json.RawMessage   `json:"final"`
	Text        string            `json:"text"`
	SentRequest json.RawMessage   `json:"sentRequest"`
}

func runResponses() error {
	var in struct {
		input
		Certificate string `json:"certificate"`
		Termination string `json:"termination"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil {
		return err
	}
	base, err := url.Parse(in.BaseURL)
	if err != nil || base.Scheme != "https" || base.Hostname() != "127.0.0.1" || base.Port() == "" || base.User != nil || strings.ContainsAny(in.BaseURL, "?#") || strings.TrimSpace(in.Token) == "" {
		return errors.New("responses driver requires an HTTPS loopback URL and synthetic token")
	}
	pem, err := os.ReadFile(in.Certificate)
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(pem) {
		return errors.New("responses driver requires a loopback test certificate")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}
	defer transport.CloseIdleConnections()
	httpClient := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client := openai.NewClient(option.WithBaseURL(in.BaseURL), option.WithAPIKey(in.Token), option.WithMaxRetries(0), option.WithHTTPClient(httpClient))
	if in.Termination != "" {
		out, err := observeResponsesTermination(ctx, cancel, client, in.Request, in.Termination)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(out)
	}
	out := responsesCapture{Events: []json.RawMessage{}, Interim: []responsesDelta{}, Calls: []responsesCall{}}
	inspect := option.WithMiddleware(func(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
		if req.GetBody == nil || out.SentRequest != nil {
			return nil, errors.New("responses driver requires one outbound JSON request")
		}
		body, err := req.GetBody()
		if err != nil {
			return nil, err
		}
		out.SentRequest, err = io.ReadAll(body)
		if err := errors.Join(err, body.Close()); err != nil {
			return nil, err
		}
		return next(req)
	})
	stream := client.Responses.NewStreaming(ctx, responses.ResponseNewParams{}, inspect, option.WithRequestBody("application/json", []byte(in.Request)))
	for stream.Next() {
		chunk := stream.Current()
		out.Events = append(out.Events, json.RawMessage(chunk.RawJSON()))
		switch event := chunk.AsAny().(type) {
		case responses.ResponseTextDeltaEvent:
			out.Interim = append(out.Interim, responsesDelta{string(event.Type), event.SequenceNumber, event.OutputIndex, event.ItemID, &event.ContentIndex, event.Delta})
		case responses.ResponseFunctionCallArgumentsDeltaEvent:
			out.Interim = append(out.Interim, responsesDelta{string(event.Type), event.SequenceNumber, event.OutputIndex, event.ItemID, nil, event.Delta})
		case responses.ResponseReasoningSummaryTextDeltaEvent:
			out.Interim = append(out.Interim, responsesDelta{string(event.Type), event.SequenceNumber, event.OutputIndex, event.ItemID, &event.SummaryIndex, event.Delta})
		case responses.ResponseCompletedEvent:
			out.Final = json.RawMessage(event.Response.RawJSON())
			out.Text = event.Response.OutputText()
			for _, output := range event.Response.Output {
				if call, ok := output.AsAny().(responses.ResponseFunctionToolCall); ok {
					out.Calls = append(out.Calls, responsesCall{CallID: call.CallID, Name: call.Name, Arguments: call.Arguments})
				}
			}
		}
	}
	if err := errors.Join(stream.Err(), stream.Close()); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}
