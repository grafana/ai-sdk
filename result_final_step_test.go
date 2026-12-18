package aisdk

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/provider"
)

func TestFinalStep_MultiStep(t *testing.T) {
	input := provider.UserText("weather?")
	for _, entry := range []string{"stream", "generate", "agent generate"} {
		t.Run(entry, func(t *testing.T) {
			model := finalStepModel()
			tools := projectionTools(t)
			stop := WithStopWhen(StepCountIs(2))
			include := WithInclude(Include{RequestBody: true})
			var got StepResult
			var ok bool
			var steps []StepResult
			switch entry {
			case "stream":
				result := StreamText(t.Context(), model, WithModelMessages(input), WithTools(tools), stop, include)
				for range result.FullStream() {
				}
				require.NoError(t, result.Err())
				got, ok = result.FinalStep()
				steps = result.Steps()
			case "generate":
				result, err := GenerateText(t.Context(), model, WithModelMessages(input), WithTools(tools), stop, include)
				require.NoError(t, err)
				got, ok = result.FinalStep()
				steps = result.Steps
			case "agent generate":
				agent := NewToolLoopAgent(model, WithToolLoopAgentOptions(WithTools(tools), stop, include))
				result, err := agent.Generate(t.Context(), WithAgentPrompt("weather?"))
				require.NoError(t, err)
				got, ok = result.FinalStep()
				steps = result.Steps
			}

			require.True(t, ok)
			require.Len(t, steps, 2)
			assert.Equal(t, steps[1], got)
			assert.Equal(t, "sunny", got.Text)
			assert.Equal(t, "answer", got.ReasoningText)
			require.Len(t, got.Reasoning, 1)
			assert.Equal(t, json.RawMessage(`{"step":2}`), got.Request.Body)
			assert.Equal(t, "final-response", got.Response.ID)
			assert.Equal(t, "second", got.Response.Headers["x-step"])
			require.Len(t, got.Response.Messages, 2)
			assert.Equal(t, provider.FinishReason{Unified: provider.FinishReasonToolCalls, Raw: "tool_use"}, got.FinishReason)
			require.Len(t, got.ToolCalls, 1)
			require.Len(t, got.ToolResults, 1)
			assert.Equal(t, "final-tool", got.ToolCalls[0].ToolCallID)
			assert.Equal(t, "final-tool", got.ToolResults[0].ToolCallID)
			require.Len(t, got.Files, 1)
			assert.Equal(t, []byte("final file"), got.Files[0].Data)
			assert.Len(t, got.Content, 5)
			assert.Equal(t, []provider.Warning{{Type: provider.WarnOther, Message: "final warning"}}, got.Warnings)
			assert.Equal(t, intPtr(7), got.Usage.InputTokens.Total)
			assert.Equal(t, json.RawMessage(`{"final":true}`), got.ProviderMetadata["mock"])
		})
	}
}

func finalStepModel() *mockModel {
	model := &mockModel{}
	model.streamFunc = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		if model.callCount == 1 {
			return &provider.StreamResult{Stream: projectionToolStepParts()}, nil
		}
		metadata := provider.ProviderMetadata{"mock": json.RawMessage(`{"final":true}`)}
		return &provider.StreamResult{
			Request: &provider.RequestMetadata{Body: json.RawMessage(`{"step":2}`)},
			Stream: projectionParts(
				provider.StreamPart{Type: provider.PartStreamStart, Warnings: []provider.Warning{{Type: provider.WarnOther, Message: "final warning"}}},
				provider.StreamPart{Type: provider.PartResponseMeta, ResponseID: "final-response", Timestamp: time.Unix(2, 0), ResponseHeaders: map[string]string{"x-step": "second"}},
				provider.StreamPart{Type: provider.PartReasoningStart, ID: "r2"},
				provider.StreamPart{Type: provider.PartReasoningDelta, ID: "r2", Delta: "answer"},
				provider.StreamPart{Type: provider.PartReasoningEnd, ID: "r2", ProviderMetadata: metadata},
				provider.StreamPart{Type: provider.PartTextStart, ID: "t2"},
				provider.StreamPart{Type: provider.PartTextDelta, ID: "t2", Delta: "sunny"},
				provider.StreamPart{Type: provider.PartTextEnd, ID: "t2", ProviderMetadata: metadata, Citations: []provider.Citation{{Source: provider.SourceInfo{SourceType: provider.SourceTypeURL, ID: "citation", URL: "https://final.test", ProviderMetadata: metadata}, StartIndex: intPtr(0)}}},
				provider.StreamPart{Type: provider.PartFile, Data: &provider.StreamFileData{Type: provider.StreamFileDataTypeData, Bytes: []byte("final file")}, MediaType: "text/plain"},
				provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "final-tool", ToolName: "weather", Input: `{"city":"LA"}`, ProviderMetadata: metadata},
				provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonToolCalls, Raw: "tool_use"}, Usage: &provider.Usage{InputTokens: provider.InputTokenUsage{Total: intPtr(7)}, Raw: json.RawMessage(`{"tokens":7}`)}, ProviderMetadata: metadata},
			),
		}, nil
	}
	return model
}

func TestFinalStep_Completion(t *testing.T) {
	t.Run("zero results", func(t *testing.T) {
		for _, f := range []func() (StepResult, bool){(&StreamTextResult{}).FinalStep, (&GenerateTextResult{}).FinalStep} {
			step, ok := f()
			assert.False(t, ok)
			assert.Equal(t, StepResult{}, step)
		}
	})

	t.Run("waits through a continuation without claiming the stream", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			continuing := make(chan struct{})
			releaseContinuation := make(chan struct{})
			finishing := make(chan struct{})
			releaseFinish := make(chan struct{})
			model := &mockModel{}
			model.streamFunc = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				if model.callCount == 1 {
					return &provider.StreamResult{Stream: projectionToolStepParts()}, nil
				}
				close(continuing)
				<-releaseContinuation
				return &provider.StreamResult{Stream: textStreamParts("complete")}, nil
			}
			result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("hello")),
				WithTools(projectionTools(t)), WithStopWhen(StepCountIs(2)), OnFinish(func(OnFinishState) {
					close(finishing)
					<-releaseFinish
				}))
			returned := make(chan StepResult, 2)
			for range cap(returned) {
				go func() {
					step, ok := result.FinalStep()
					assert.True(t, ok)
					returned <- step
				}()
			}
			<-continuing
			synctest.Wait()
			assert.Empty(t, returned)
			drained := make(chan []string, 1)
			go func() {
				var events []string
				for part := range result.FullStream() {
					switch p := part.(type) {
					case StreamStart:
						events = append(events, "start")
					case StreamStartStep:
						events = append(events, "start-step")
					case StreamTextDelta:
						events = append(events, p.Text)
					case StreamFinishStep:
						events = append(events, "finish-step")
					case StreamFinish:
						events = append(events, "finish")
					}
				}
				drained <- events
			}()
			close(releaseContinuation)
			<-finishing
			synctest.Wait()
			assert.Empty(t, returned)
			close(releaseFinish)

			assert.Equal(t, []string{"start", "start-step", "checking", "finish-step",
				"start-step", "complete", "finish-step", "finish"}, <-drained)
			require.NoError(t, result.Err())
			steps := result.Steps()
			require.Len(t, steps, 2)
			for range cap(returned) {
				assert.Equal(t, steps[1], <-returned)
			}
		})
	})

	boom := errors.New("provider failed")
	terminalError := provider.NewAPICallError(provider.APICallErrorOptions{Message: "provider stream failed"})
	for _, tc := range []struct {
		name      string
		completed bool
		mode      string
		wantErr   error
		wantText  string
	}{
		{name: "initial error", mode: "error", wantErr: boom},
		{name: "continuation error", completed: true, mode: "error", wantErr: boom, wantText: "checking"},
		{name: "recorded error step", completed: true, mode: "terminal error", wantErr: terminalError, wantText: "partial"},
		{name: "empty continuation EOF", completed: true, mode: "empty EOF", wantErr: ErrNoOutputGenerated, wantText: "checking"},
		{name: "partial continuation EOF", completed: true, mode: "partial EOF", wantText: "partial"},
		{name: "initial mid-step cancellation", mode: "cancel"},
		{name: "continuation mid-step cancellation", completed: true, mode: "cancel", wantText: "checking"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			model := &mockModel{}
			body := json.RawMessage(`{"providerRequest":true}`)
			model.streamFunc = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				request := &provider.RequestMetadata{Body: body}
				if tc.completed && model.callCount == 1 {
					return &provider.StreamResult{Stream: projectionToolStepParts(), Request: request}, nil
				}
				switch tc.mode {
				case "error":
					return nil, boom
				case "empty EOF":
					return &provider.StreamResult{Stream: projectionParts(provider.StreamPart{Type: provider.PartStreamStart}), Request: request}, nil
				case "terminal error":
					return &provider.StreamResult{Stream: projectionParts(
						provider.StreamPart{Type: provider.PartTextStart, ID: "failed"},
						provider.StreamPart{Type: provider.PartTextDelta, ID: "failed", Delta: "partial"},
						provider.StreamPart{Type: provider.PartError, APICallError: terminalError},
					), Request: request}, nil
				}
				pending := make(chan provider.StreamPart, 2)
				pending <- provider.StreamPart{Type: provider.PartTextStart, ID: "unfinished"}
				pending <- provider.StreamPart{Type: provider.PartTextDelta, ID: "unfinished", Delta: "partial"}
				if tc.mode == "partial EOF" {
					close(pending)
				}
				return &provider.StreamResult{Stream: pending, Request: request}, nil
			}
			result := StreamText(ctx, model, WithModelMessages(provider.UserText("hi")), WithTools(projectionTools(t)),
				WithStopWhen(StepCountIs(3)), WithMaxRetries(0), WithInclude(Include{RequestBody: true}), OnChunk(func(state OnChunkState) {
					if delta, ok := state.Chunk.(StreamTextDelta); ok && delta.ID == "unfinished" && tc.mode == "cancel" {
						cancel()
					}
				}))
			var aborted bool
			var started int
			for part := range result.FullStream() {
				switch part := part.(type) {
				case StreamAbort:
					aborted = true
				case StreamStartStep:
					started++
					assert.Equal(t, &RequestMetadata{Body: body}, part.Request)
				}
			}
			assert.ErrorIs(t, result.Err(), tc.wantErr)
			assert.Equal(t, tc.mode == "cancel", aborted)
			final, ok := result.FinalStep()
			steps := result.Steps()
			wantStarted := len(steps)
			if tc.mode == "cancel" {
				wantStarted++
			}
			assert.Equal(t, wantStarted, started)
			for _, step := range steps {
				assert.Equal(t, body, step.Request.Body)
			}
			switch {
			case tc.mode == "partial EOF":
				require.Len(t, steps, 2)
				assert.Equal(t, provider.FinishReasonOther, final.FinishReason.Unified)
			case tc.mode == "terminal error":
				require.Len(t, steps, 2)
				assert.Equal(t, provider.FinishReasonError, final.FinishReason.Unified)
			case tc.completed:
				require.Len(t, steps, 1)
			default:
				assert.Empty(t, steps)
				assert.False(t, ok)
				assert.Equal(t, StepResult{}, final)
				return
			}
			require.True(t, ok)
			assert.Equal(t, tc.wantText, final.Text)
			assert.Equal(t, steps[len(steps)-1], final)
		})
	}

	for _, tc := range []struct {
		name   string
		cancel bool
		err    error
	}{
		{name: "error", err: boom},
		{name: "cancellation", cancel: true, err: context.Canceled},
	} {
		t.Run("collected "+tc.name+" returns an error without a result", func(t *testing.T) {
			model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) { return nil, boom }}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.cancel {
				cancel()
			}
			result, err := GenerateText(ctx, model, WithModelMessages(provider.UserText("hi")), WithMaxRetries(0))
			assert.ErrorIs(t, err, tc.err)
			assert.Nil(t, result)
			agent := NewToolLoopAgent(model, WithToolLoopAgentOptions(WithMaxRetries(0)))
			result, err = agent.Generate(ctx, WithAgentPrompt("hi"))
			assert.ErrorIs(t, err, tc.err)
			assert.Nil(t, result)
		})
	}
}

func TestFinalStep_ValueCopyAndConcurrentReads(t *testing.T) {
	input := WithModelMessages(provider.UserText("weather?"))
	tools := WithTools(projectionTools(t))
	stop := WithStopWhen(StepCountIs(2))
	stream := StreamText(t.Context(), finalStepModel(), input, tools, stop)
	for range stream.FullStream() {
	}
	require.NoError(t, stream.Err())
	collected, err := GenerateText(t.Context(), finalStepModel(), input, tools, stop)
	require.NoError(t, err)

	for _, tc := range []struct {
		name  string
		final func() (StepResult, bool)
		steps []StepResult
	}{
		{name: "stream", final: stream.FinalStep, steps: stream.Steps()},
		{name: "generate", final: collected.FinalStep, steps: collected.Steps},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Len(t, tc.steps, 2)
			want := tc.steps[1]

			var readers sync.WaitGroup
			for range 4 {
				readers.Go(func() {
					step, ok := tc.final()
					assert.True(t, ok)
					assert.Equal(t, want, step)
				})
			}
			readers.Wait()

			step, ok := tc.final()
			require.True(t, ok)
			require.Len(t, want.Files, 1)
			require.Len(t, step.Files, 1)
			require.NotEmpty(t, want.Files[0].Data)
			require.NotEmpty(t, step.Files[0].Data)
			assert.Same(t, &want.Files[0].Data[0], &step.Files[0].Data[0])
			assert.Same(t, want.Usage.InputTokens.Total, step.Usage.InputTokens.Total)
			step.Text = "changed"
			step.Files = nil
			step.Response.Headers = nil
			assert.NotEqual(t, want, step)
			again, ok := tc.final()
			assert.True(t, ok)
			assert.Equal(t, want, tc.steps[1])
			assert.Equal(t, want, again)
		})
	}
}
