package provider

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"
)

// StreamPartType identifies the type of a provider stream event.
type StreamPartType string

const (
	PartTextStart           StreamPartType = "text-start"
	PartTextDelta           StreamPartType = "text-delta"
	PartTextEnd             StreamPartType = "text-end"
	PartReasoningStart      StreamPartType = "reasoning-start"
	PartReasoningDelta      StreamPartType = "reasoning-delta"
	PartReasoningEnd        StreamPartType = "reasoning-end"
	PartToolInputStart      StreamPartType = "tool-input-start"
	PartToolInputDelta      StreamPartType = "tool-input-delta"
	PartToolInputEnd        StreamPartType = "tool-input-end"
	PartToolCall            StreamPartType = "tool-call"
	PartToolResult          StreamPartType = "tool-result"
	PartSource              StreamPartType = "source"
	PartFile                StreamPartType = "file"
	PartStreamStart         StreamPartType = "stream-start"
	PartResponseMeta        StreamPartType = "response-metadata"
	PartFinish              StreamPartType = "finish"
	PartRaw                 StreamPartType = "raw"
	PartError               StreamPartType = "error"
	PartToolApprovalRequest StreamPartType = "tool-approval-request"
	PartCustom              StreamPartType = "custom"
	PartReasoningFile       StreamPartType = "reasoning-file"
)

// StreamFileDataType identifies a generated stream file data variant.
type StreamFileDataType string

const (
	// StreamFileDataTypeData identifies inline bytes or base64 data.
	StreamFileDataTypeData StreamFileDataType = "data"
	// StreamFileDataTypeURL identifies a URL pointing to generated file data.
	StreamFileDataTypeURL StreamFileDataType = "url"
)

// StreamFileData represents generated file data in a stream part. At most one
// of Bytes, Base64, or URL should be set; the data variant may be empty.
type StreamFileData struct {
	Type   StreamFileDataType `json:"-"`
	Bytes  []byte             `json:"-"`
	Base64 string             `json:"-"`
	URL    string             `json:"-"`
	// OriginalURL preserves the original opaque URI on the URL arm; nil omits it.
	OriginalURL *string `json:"-"`
}

// MarshalJSON emits the upstream LanguageModelV4 generated-file data union.
func (d StreamFileData) MarshalJSON() ([]byte, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}

	dataType := d.dataType()
	if dataType == StreamFileDataTypeData {
		data := d.Base64
		if d.Bytes != nil {
			data = base64.StdEncoding.EncodeToString(d.Bytes)
		}
		return json.Marshal(struct {
			Type StreamFileDataType `json:"type"`
			Data string             `json:"data"`
		}{Type: dataType, Data: data})
	}
	return json.Marshal(struct {
		Type        StreamFileDataType `json:"type"`
		URL         string             `json:"url"`
		OriginalURL *string            `json:"originalUrl,omitempty"`
	}{Type: dataType, URL: d.URL, OriginalURL: d.OriginalURL})
}

// UnmarshalJSON decodes the upstream LanguageModelV4 generated-file data union.
func (d *StreamFileData) UnmarshalJSON(data []byte) error {
	var value DataContent
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	var decoded StreamFileData
	switch {
	case value.IsData():
		decoded = StreamFileData{Type: StreamFileDataTypeData, Base64: value.Base64}
	case value.IsURL():
		decoded = StreamFileData{Type: StreamFileDataTypeURL, URL: value.URL, OriginalURL: value.OriginalURL}
	default:
		return errors.New("provider: unsupported stream file-data variant")
	}
	if err := decoded.Validate(); err != nil {
		return err
	}
	*d = decoded
	return nil
}

// Validate returns an error when generated file data sources conflict or a URL is empty.
func (d StreamFileData) Validate() error {
	if d.OriginalURL != nil && d.dataType() != StreamFileDataTypeURL {
		return errors.New("provider: originalUrl requires URL arm")
	}
	switch d.dataType() {
	case StreamFileDataTypeData:
		if d.URL != "" || (d.Bytes != nil && d.Base64 != "") {
			return errors.New("provider: stream file data has multiple data sources set (exactly one of Bytes, Base64, URL should be set)")
		}
	case StreamFileDataTypeURL:
		if d.URL == "" {
			return errors.New("provider: stream file data URL is empty")
		}
		if d.Bytes != nil || d.Base64 != "" {
			return errors.New("provider: stream file data has multiple data sources set (exactly one of Bytes, Base64, URL should be set)")
		}
	default:
		return errors.New("provider: stream file data has no data set")
	}
	return nil
}

func (d StreamFileData) dataType() StreamFileDataType {
	if d.Type != "" {
		return d.Type
	}
	if d.Bytes != nil || d.Base64 != "" {
		return StreamFileDataTypeData
	}
	if d.URL != "" {
		return StreamFileDataTypeURL
	}
	return ""
}

// StreamPart is a single event from a provider's streaming response.
// The Type field determines which other fields are populated.
//
// All fields are JSON-serializable so a StreamPart round-trips losslessly
// through the wire. Errors are carried via [StreamPart.APICallError] (set on
// PartError parts) rather than a Go-native error value, because Go errors
// are not generally serializable.
type StreamPart struct {
	Type StreamPartType `json:"type"`

	ID               string            `json:"id,omitempty"`
	Delta            string            `json:"delta,omitempty"`
	ToolCallID       string            `json:"toolCallId,omitempty"`
	ToolName         string            `json:"toolName,omitempty"`
	InputEncoding    ToolInputEncoding `json:"inputEncoding,omitempty"`
	Input            string            `json:"input,omitempty"` // stringified JSON for tool-call
	ProviderExecuted bool              `json:"providerExecuted,omitempty"`
	IsError          bool              `json:"isError,omitempty"`
	Dynamic          *bool             `json:"dynamic,omitempty"`
	Preliminary      *bool             `json:"preliminary,omitempty"`
	Title            string            `json:"title,omitempty"`

	// Result is populated for PartToolResult parts and contains the raw JSON
	// value returned by the provider-executed tool.
	Result json.RawMessage `json:"result,omitempty"`

	Kind       string `json:"kind,omitempty"`
	ApprovalID string `json:"approvalId,omitempty"`
	Signature  string `json:"signature,omitempty"`
	Approved   *bool  `json:"approved,omitempty"`
	Reason     string `json:"reason,omitempty"`

	Source *SourceInfo     `json:"source,omitempty"`
	Data   *StreamFileData `json:"data,omitempty"`

	MediaType string    `json:"mediaType,omitempty"`
	Filename  string    `json:"filename,omitempty"`
	Warnings  []Warning `json:"warnings,omitempty"`

	ResponseID      string            `json:"-"`
	ModelID         string            `json:"modelId,omitempty"`
	Provider        string            `json:"provider,omitempty"`
	Timestamp       time.Time         `json:"timestamp,omitempty"`
	ResponseHeaders map[string]string `json:"responseHeaders,omitempty"`

	Usage        *Usage        `json:"usage,omitempty"`
	FinishReason *FinishReason `json:"finishReason,omitempty"`

	Citations []Citation `json:"citations,omitzero"`

	RawValue json.RawMessage `json:"rawValue,omitempty"`

	// APICallError is populated when Type is PartError. Producers MUST wrap
	// any error into an *APICallError before emitting a PartError event so the
	// retryability bit and HTTP status survive JSON serialization.
	APICallError *APICallError `json:"apiCallError,omitempty"`

	ProviderMetadata ProviderMetadata `json:"providerMetadata,omitempty"`
}

// streamTimestampLayout matches JavaScript's Date#toISOString.
const streamTimestampLayout = "2006-01-02T15:04:05.000Z"

// MarshalJSON emits the upstream Vercel AI SDK LanguageModelV4 stream-part
// JSON shape. In addition to mapping the "id" field (ResponseID for
// response-metadata parts, ID for all others), it reconciles divergent parts.
//
// It works by marshaling the flat struct once (via the "alias" type to avoid
// recursion), unmarshaling that into a map, mutating only the keys that differ
// from upstream, and re-marshaling. The transformed types and their mappings:
//
//   - text-delta / reasoning-delta / tool-input-delta: preserves the required `delta` field when empty
//   - tool-call: preserves the required `input` field when empty
//   - tool-result: suppresses the Go-only `providerExecuted` field
//   - source:                nested `source` -> flat `sourceType`/`id`/`url`/`title`/`mediaType`/`filename`
//   - error:                 `apiCallError` -> `error`
//   - stream-start:          always emits `warnings`, empty when there are none
//   - all types:             zero-value `timestamp` is suppressed; others are UTC with milliseconds
//
// Every other type flows through unchanged via the base alias marshal, so a new
// struct field with a plain json tag Just Works for non-transformed types. A
// new field on one of the transformed types above may need explicit handling in
// the corresponding switch case.
func (p StreamPart) MarshalJSON() ([]byte, error) {
	type alias StreamPart
	id := p.ID
	if p.Type == PartResponseMeta {
		id = p.ResponseID
	}
	cp := p
	cp.ID = ""
	cp.ResponseID = ""
	base, err := json.Marshal(struct {
		*alias
		ID string `json:"id,omitempty"`
	}{
		alias: (*alias)(&cp),
		ID:    id,
	})
	if err != nil {
		return nil, err
	}

	var m map[string]json.RawMessage
	if err := json.Unmarshal(base, &m); err != nil {
		return nil, err
	}

	// Suppress zero-value timestamps that leak from the flat struct and encode
	// the rest as JavaScript's Date#toISOString does (UTC, milliseconds).
	if p.Timestamp.IsZero() {
		delete(m, "timestamp")
	} else {
		timestamp, terr := json.Marshal(p.Timestamp.UTC().Format(streamTimestampLayout))
		if terr != nil {
			return nil, terr
		}
		m["timestamp"] = timestamp
	}

	switch p.Type {
	case PartStreamStart:
		if len(p.Warnings) == 0 {
			m["warnings"] = json.RawMessage("[]")
		}
	case PartTextDelta, PartReasoningDelta, PartToolInputDelta:
		delta, derr := json.Marshal(p.Delta)
		if derr != nil {
			return nil, derr
		}
		m["delta"] = delta
	case PartToolCall:
		if p.Input == "" {
			m["input"] = json.RawMessage(`""`)
		}
	case PartToolResult:
		delete(m, "providerExecuted")
	case PartSource:
		delete(m, "source")
		if p.Source != nil {
			s := p.Source
			setJSONString(m, "sourceType", string(s.SourceType))
			setJSONString(m, "id", s.ID)
			setJSONString(m, "url", s.URL)
			setJSONString(m, "title", s.Title)
			setJSONString(m, "mediaType", s.MediaType)
			setJSONString(m, "filename", s.Filename)
			if len(s.ProviderMetadata) > 0 {
				pmb, merr := json.Marshal(s.ProviderMetadata)
				if merr != nil {
					return nil, merr
				}
				m["providerMetadata"] = pmb
			}
		}
	case PartError:
		delete(m, "apiCallError")
		if p.APICallError != nil {
			eb, eerr := json.Marshal(p.APICallError)
			if eerr != nil {
				return nil, eerr
			}
			m["error"] = eb
		}
	}

	return json.Marshal(m)
}

// setJSONString sets m[key] to the JSON-encoded string v, or removes it when v
// is empty.
func setJSONString(m map[string]json.RawMessage, key, v string) {
	if v == "" {
		delete(m, key)
		return
	}
	b, _ := json.Marshal(v)
	m[key] = b
}

// UnmarshalJSON decodes LanguageModelV4 stream parts. Unrepresentable file and
// source payloads are left unset, while arbitrary error details become messages.
func (p *StreamPart) UnmarshalJSON(data []byte) error {
	type alias StreamPart
	var wire struct {
		alias
		Data         json.RawMessage `json:"data"`
		SourceType   json.RawMessage `json:"sourceType"`
		URL          json.RawMessage `json:"url"`
		Error        json.RawMessage `json:"error"`
		Source       json.RawMessage `json:"source"`
		APICallError json.RawMessage `json:"apiCallError"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}

	*p = StreamPart(wire.alias)
	switch p.Type {
	case PartResponseMeta:
		p.ResponseID, p.ID = p.ID, ""
	case PartFile, PartReasoningFile:
		if len(wire.Data) != 0 && string(wire.Data) != "null" {
			var fileData StreamFileData
			if err := json.Unmarshal(wire.Data, &fileData); err == nil {
				p.Data = &fileData
			}
		}
	case PartSource:
		var sourceType SourceType
		var url string
		if len(wire.SourceType) != 0 && json.Unmarshal(wire.SourceType, &sourceType) == nil && sourceType != "" &&
			(len(wire.URL) == 0 || json.Unmarshal(wire.URL, &url) == nil) {
			p.Source = &SourceInfo{
				SourceType:       sourceType,
				ID:               p.ID,
				URL:              url,
				Title:            p.Title,
				MediaType:        p.MediaType,
				Filename:         p.Filename,
				ProviderMetadata: p.ProviderMetadata,
			}
			p.ID, p.Title, p.MediaType, p.Filename, p.ProviderMetadata = "", "", "", "", nil
		}
	case PartError:
		if len(wire.Error) != 0 && string(wire.Error) != "null" {
			var ae APICallError
			if wire.Error[0] == '{' && json.Unmarshal(wire.Error, &ae) == nil && (ae.Message != "" || ae.StatusCode != 0) {
				p.APICallError = &ae
			} else {
				p.APICallError = NewAPICallError(APICallErrorOptions{Message: rawErrorMessage(wire.Error)})
			}
		}
	}
	return nil
}

// rawErrorMessage renders an upstream `error` stream-part payload as a plain
// message string: a JSON string is unquoted, anything else is returned as its
// compact JSON text. Used to preserve error detail when the payload is not an
// APICallError-shaped object.
func rawErrorMessage(raw json.RawMessage) string {
	if len(raw) > 0 && raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			return s
		}
	}
	return string(raw)
}

// SourceType identifies the kind of reference source.
type SourceType string

const (
	SourceTypeURL      SourceType = "url"
	SourceTypeDocument SourceType = "document"
)

// SourceInfo describes a reference source in a stream event.
type SourceInfo struct {
	SourceType       SourceType       `json:"sourceType"`
	ID               string           `json:"id,omitempty"`
	URL              string           `json:"url,omitempty"`
	Title            string           `json:"title,omitempty"`
	MediaType        string           `json:"mediaType,omitempty"`
	Filename         string           `json:"filename,omitempty"`
	ProviderMetadata ProviderMetadata `json:"providerMetadata,omitempty"`
}

// StreamResult is returned by LanguageModel.DoStream.
type StreamResult struct {
	Stream   <-chan StreamPart
	Request  *RequestMetadata
	Response *ResponseHeaders
}
