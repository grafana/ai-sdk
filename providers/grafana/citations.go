package grafana

import (
	"encoding/json"
	"errors"

	"github.com/grafana/ai-sdk/provider"
)

func decodeCitations(raw json.RawMessage) ([]provider.Citation, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var entries []struct {
		Source     json.RawMessage         `json:"source"`
		StartIndex optionalNonNull[int]    `json:"startIndex"`
		EndIndex   optionalNonNull[int]    `json:"endIndex"`
		CitedText  optionalNonNull[string] `json:"citedText"`
	}
	if json.Unmarshal(raw, &entries) != nil || entries == nil {
		return nil, errors.New("grafana: invalid citations")
	}
	citations := make([]provider.Citation, 0, len(entries))
	for _, value := range entries {
		if !value.StartIndex.valid() || !value.EndIndex.valid() || !value.CitedText.valid() {
			return nil, errors.New("grafana: invalid citation field")
		}
		if !validSafeCounts(value.StartIndex.value, value.EndIndex.value) {
			return nil, errors.New("grafana: invalid citation index")
		}
		source, err := decodeSource(value.Source)
		if err != nil {
			return nil, err
		}
		citations = append(citations, provider.Citation{Source: *source, StartIndex: value.StartIndex.value, EndIndex: value.EndIndex.value, CitedText: value.CitedText.value})
	}
	return citations, nil
}
