package anthropic

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/grafana/ai-sdk/provider"
)

const vertexLabelsHeader = "x-vertex-ai-labels"

// VertexOptions carries options for Anthropic models on Google Vertex AI from
// CallOptions.ProviderOptions["vertex"]. Other Anthropic models ignore it.
type VertexOptions struct {
	// Labels attributes usage in Google Cloud billing. A non-nil map is sent as
	// the x-vertex-ai-labels header, unless the call's Headers set that header.
	Labels map[string]string `json:"labels,omitzero"`
}

// ProviderKey returns the provider options namespace.
func (VertexOptions) ProviderKey() string { return "vertex" }

// UnmarshalJSON rejects a null label value, which encoding/json would otherwise
// decode as an empty string.
func (o *VertexOptions) UnmarshalJSON(data []byte) error {
	var raw struct {
		Labels map[string]*string `json:"labels"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	o.Labels = nil
	if raw.Labels == nil {
		return nil
	}
	o.Labels = make(map[string]string, len(raw.Labels))
	for key, value := range raw.Labels {
		if value == nil {
			return fmt.Errorf("label %q must be a string", key)
		}
		o.Labels[key] = *value
	}
	return nil
}

// vertexLabelOptions returns the request option for the labels of one call. It
// goes before the call's headers, so that an explicit header replaces it.
func (m *model) vertexLabelOptions(opts provider.ProviderOptions) ([]option.RequestOption, error) {
	if !m.isVertex {
		return nil, nil
	}
	vertex, _, err := provider.ResolveOption[VertexOptions](opts, "vertex")
	if err != nil {
		return nil, fmt.Errorf("anthropic: invalid provider options: %w", err)
	}
	if vertex.Labels == nil {
		return nil, nil
	}
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(vertex.Labels); err != nil {
		return nil, fmt.Errorf("anthropic: encoding vertex labels: %w", err)
	}
	value := base64.StdEncoding.EncodeToString(bytes.TrimSuffix(encoded.Bytes(), []byte("\n")))
	return []option.RequestOption{option.WithHeader(vertexLabelsHeader, value)}, nil
}
