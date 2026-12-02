package grafana

import (
	"encoding/json"
	"errors"

	"github.com/grafana/ai-sdk/provider"
)

type wireFile struct {
	*wirePartMetadata
	MediaType *string         `json:"mediaType"`
	Data      json.RawMessage `json:"data"`
}

func decodeFilePart(raw []byte, metadata *wirePartMetadata) (*provider.StreamFileData, string, error) {
	value := wireFile{wirePartMetadata: metadata}
	if json.Unmarshal(raw, &value) != nil || value.MediaType == nil {
		return nil, "", errors.New("grafana: invalid file part")
	}
	file, err := decodeReasoningFile(value.Data)
	return file, *value.MediaType, err
}

func decodeReasoningFile(raw json.RawMessage) (*provider.StreamFileData, error) {
	kind, err := decodeType[provider.StreamFileDataType](raw)
	if err != nil {
		return nil, errors.New("grafana: invalid reasoning file")
	}
	file := &provider.StreamFileData{Type: kind}
	switch kind {
	case provider.StreamFileDataTypeData:
		var value struct {
			Data *string `json:"data"`
		}
		if json.Unmarshal(raw, &value) != nil || value.Data == nil {
			return nil, errors.New("grafana: invalid reasoning inline data")
		}
		file.Base64 = *value.Data
	case provider.StreamFileDataTypeURL:
		var value struct {
			URL         *string                 `json:"url"`
			OriginalURL optionalNonNull[string] `json:"originalUrl"`
		}
		if json.Unmarshal(raw, &value) != nil || value.URL == nil || !value.OriginalURL.valid() {
			return nil, errors.New("grafana: invalid reasoning URL")
		}
		file.URL = *value.URL
		file.OriginalURL = value.OriginalURL.value
	default:
		return nil, errors.New("grafana: unsupported reasoning file arm")
	}
	if err := file.Validate(); err != nil {
		return nil, err
	}
	return file, nil
}
