package aisdk

import (
	"encoding/json"
	"maps"
	"slices"

	"github.com/grafana/ai-sdk/provider"
)

// Include controls which request data to retain in step results and step-start events.
type Include struct {
	RequestBody     bool
	RequestMessages bool
}

// WithInclude opts into retaining request data in StreamText and GenerateText.
// By default neither the body nor the messages are retained. An explicit Agent
// call option overrides any reusable Include setting for that call.
func WithInclude(include Include) Option {
	return sharedOption{fn: func(c *baseConfig) { c.include = &include }}
}

// RequestMetadata holds the opted-in request data for a model step.
// The step-start event and recorded step share this data; treat it as read-only.
type RequestMetadata struct {
	// Body is the provider's outbound body, when available.
	Body json.RawMessage `json:"body,omitempty"`
	// Messages are the effective model messages before provider prompt normalization,
	// including system instructions when present. The snapshot shares non-raw typed
	// provider options with the input messages.
	Messages []provider.Message `json:"messages,omitempty"`
}

func (i *Include) requestMessages(messages []provider.Message) []provider.Message {
	if i == nil || !i.RequestMessages {
		return nil
	}
	return cloneRequestMessages(messages)
}

func (i *Include) filterStepRequest(request *RequestMetadata) *RequestMetadata {
	if i == nil || request == nil {
		return nil
	}
	var retained RequestMetadata
	if i.RequestBody {
		retained.Body = request.Body
	}
	if i.RequestMessages {
		retained.Messages = request.Messages
	}
	return retained.forStepStart()
}

func (r RequestMetadata) forStepStart() *RequestMetadata {
	if r.Body == nil && r.Messages == nil {
		return nil
	}
	return &r
}

func cloneRequestMessages(messages []provider.Message) []provider.Message {
	out := slices.Clone(messages)
	for i := range out {
		message := &out[i]
		message.ProviderOptions = cloneRequestOptions(message.ProviderOptions)
		message.Content = slices.Clone(message.Content)
		for j := range message.Content {
			part := &message.Content[j]
			part.Data = cloneRequestData(part.Data)
			part.Input = slices.Clone(part.Input)
			part.ProviderOptions = cloneRequestOptions(part.ProviderOptions)
			if part.Filename != nil {
				part.Filename = new(*part.Filename)
			}
			if part.Approved != nil {
				part.Approved = new(*part.Approved)
			}
			if part.Output != nil {
				output := *part.Output
				output.JSON = slices.Clone(output.JSON)
				output.ProviderOptions = cloneRequestOptions(output.ProviderOptions)
				if output.Reason != nil {
					output.Reason = new(*output.Reason)
				}
				output.Content = slices.Clone(output.Content)
				for k := range output.Content {
					item := &output.Content[k]
					item.Data = cloneRequestData(item.Data)
					item.ProviderOptions = cloneRequestOptions(item.ProviderOptions)
					if item.Filename != nil {
						item.Filename = new(*item.Filename)
					}
				}
				part.Output = &output
			}
		}
	}
	return out
}

func cloneRequestData(data *provider.DataContent) *provider.DataContent {
	if data == nil {
		return nil
	}
	out := *data
	out.Bytes = slices.Clone(data.Bytes)
	out.Reference = slices.Clone(data.Reference)
	if data.OriginalURL != nil {
		out.OriginalURL = new(*data.OriginalURL)
	}
	return &out
}

func cloneRequestOptions(options provider.ProviderOptions) provider.ProviderOptions {
	out := maps.Clone(options)
	for key, value := range out {
		switch value := value.(type) {
		case provider.RawProviderOption:
			value.Raw = slices.Clone(value.Raw)
			out[key] = value
		case *provider.RawProviderOption:
			if value != nil {
				out[key] = &provider.RawProviderOption{Key: value.Key, Raw: slices.Clone(value.Raw)}
			}
		}
	}
	return out
}
