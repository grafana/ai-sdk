package grafana

import (
	"encoding/json"
	"errors"

	"github.com/grafana/ai-sdk/provider"
)

type wireSource struct {
	wirePartMetadata
	ID *string `json:"id"`
}

func decodeSource(data []byte) (*provider.SourceInfo, error) {
	invalid := func() (*provider.SourceInfo, error) {
		return nil, errors.New("grafana: invalid source")
	}
	var discriminator struct {
		Type       *provider.GenerateContentType `json:"type"`
		SourceType *provider.SourceType          `json:"sourceType"`
	}
	if json.Unmarshal(data, &discriminator) != nil || discriminator.Type == nil || *discriminator.Type != provider.ContentSource || discriminator.SourceType == nil {
		return invalid()
	}
	source := &provider.SourceInfo{SourceType: *discriminator.SourceType}
	var base wireSource
	switch source.SourceType {
	case provider.SourceTypeURL:
		value := struct {
			*wireSource
			URL   *string                 `json:"url"`
			Title optionalNonNull[string] `json:"title"`
		}{wireSource: &base}
		if json.Unmarshal(data, &value) != nil || value.URL == nil || !value.Title.valid() {
			return invalid()
		}
		source.URL = *value.URL
		if value.Title.value != nil {
			source.Title = *value.Title.value
		}
	case provider.SourceTypeDocument:
		value := struct {
			*wireSource
			MediaType *string                 `json:"mediaType"`
			Title     *string                 `json:"title"`
			Filename  optionalNonNull[string] `json:"filename"`
		}{wireSource: &base}
		if json.Unmarshal(data, &value) != nil || value.MediaType == nil || value.Title == nil || !value.Filename.valid() {
			return invalid()
		}
		source.MediaType, source.Title = *value.MediaType, *value.Title
		if value.Filename.value != nil {
			source.Filename = *value.Filename.value
		}
	default:
		return invalid()
	}
	if base.ID == nil {
		return invalid()
	}
	metadata, err := decodeProviderMetadata(base.Metadata)
	if err != nil {
		return invalid()
	}
	source.ID, source.ProviderMetadata = *base.ID, metadata
	return source, nil
}
