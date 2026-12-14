package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/responses"
)

type responsesDelta struct {
	Sequence int64  `json:"sequence"`
	Value    string `json:"value"`
}

type responsesCall struct {
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type responsesCapture struct {
	Call    *responsesCall    `json:"call,omitempty"`
	Events  []json.RawMessage `json:"events"`
	Interim []responsesDelta  `json:"interim"`
	Final   json.RawMessage   `json:"final"`
	Text    string            `json:"text"`
}

func runResponses() error {
	var in input
	if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client := openai.NewClient(option.WithBaseURL(in.BaseURL), option.WithAPIKey(in.Token), option.WithMaxRetries(0))
	stream := client.Responses.NewStreaming(ctx, param.Override[responses.ResponseNewParams](in.Request))
	out := responsesCapture{Events: []json.RawMessage{}, Interim: []responsesDelta{}}
	for stream.Next() {
		chunk := stream.Current()
		out.Events = append(out.Events, json.RawMessage(chunk.RawJSON()))
		switch event := chunk.AsAny().(type) {
		case responses.ResponseTextDeltaEvent:
			out.Interim = append(out.Interim, responsesDelta{event.SequenceNumber, event.Delta})
		case responses.ResponseFunctionCallArgumentsDeltaEvent:
			out.Interim = append(out.Interim, responsesDelta{event.SequenceNumber, event.Delta})
		case responses.ResponseCompletedEvent:
			out.Final = json.RawMessage(event.Response.RawJSON())
			out.Text = event.Response.OutputText()
			for _, output := range event.Response.Output {
				if call, ok := output.AsAny().(responses.ResponseFunctionToolCall); ok {
					out.Call = &responsesCall{CallID: call.CallID, Name: call.Name, Arguments: call.Arguments}
				}
			}
		}
	}
	if err := errors.Join(stream.Err(), stream.Close()); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}
