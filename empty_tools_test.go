package aisdk

import (
	"context"
	"testing"

	"github.com/grafana/ai-sdk/middleware"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEmptyTools_ModelCall(t *testing.T) {
	tool := Tool{InputSchema: testMustSchema(t, `{"type":"object"}`)}
	defaults := []provider.Tool{{Type: provider.ToolTypeFunction, Name: "default", InputSchema: tool.InputSchema.JSON()}}
	for _, tc := range []struct {
		name    string
		options []Option
		want    []provider.Tool
	}{
		{name: "omitted"},
		{name: "nonempty", options: []Option{WithTools(ToolSet{"weather": tool})}, want: []provider.Tool{{Type: provider.ToolTypeFunction, Name: "weather", InputSchema: tool.InputSchema.JSON()}}},
		{name: "empty", options: []Option{WithTools(ToolSet{})}},
		{name: "routed fully filtered", options: []Option{WithTools(ToolSet{"weather": tool}), WithToolRoutes(ToolRoutes{"weather": {Direct: true}}), WithActiveTools()}},
		{name: "fully filtered", options: []Option{WithTools(ToolSet{"weather": tool}), WithActiveTools()}},
		{name: "unknown active name", options: []Option{WithTools(ToolSet{"weather": tool}), WithActiveTools("missing")}},
		{name: "prepare step empty", options: []Option{WithTools(ToolSet{"weather": tool}), WithPrepareStep(func(PrepareStepState) (*PrepareStepResult, error) {
			return &PrepareStepResult{ActiveTools: []string{}}, nil
		})}},
	} {
		for _, useDefaults := range []bool{false, true} {
			for _, generate := range []bool{false, true} {
				name := tc.name + "/stream"
				if generate {
					name = tc.name + "/generate"
				}
				if useDefaults {
					name += "/defaults"
				}
				t.Run(name, func(t *testing.T) {
					base := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
						if tc.want != nil {
							assert.Equal(t, tc.want, opts.Tools)
						} else if useDefaults {
							assert.Equal(t, defaults, opts.Tools)
						} else {
							assert.Nil(t, opts.Tools)
						}
						return &provider.StreamResult{Stream: textStreamParts("ok")}, nil
					}}
					var model provider.LanguageModel = base
					if useDefaults {
						model = middleware.WrapLanguageModel(model, middleware.DefaultSettings(middleware.DefaultSettingsOptions{Tools: defaults}))
					}
					opts := append([]Option{WithModelMessages(provider.UserText("hello"))}, tc.options...)
					if generate {
						generateOpts := make([]GenerateOption, len(opts))
						for i, opt := range opts {
							generateOpts[i] = opt
						}
						_, err := GenerateText(t.Context(), model, generateOpts...)
						require.NoError(t, err)
					} else {
						streamOpts := make([]StreamOption, len(opts))
						for i, opt := range opts {
							streamOpts[i] = opt
						}
						result := StreamText(t.Context(), model, streamOpts...)
						for range result.FullStream() {
						}
						require.NoError(t, result.Err())
					}
					assert.Equal(t, 1, base.callCount)
				})
			}
		}
	}
}
