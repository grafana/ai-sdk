package nativemodel

import (
	"encoding/json"
	"encoding/json/jsontext"

	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/bedrock"
)

func (e *bedrockEvidence) mantleError(api *provider.APICallError) *provider.APICallError {
	discriminator := bedrock.HTTPErrorType(api.ResponseHeaders, []byte(api.ResponseBody))
	if isBedrockAuthError(api, discriminator) || decodeMantleEvent([]byte(api.ResponseBody)).authFailure() {
		return bedrockAuthError(api)
	}
	return e.projectError(api, discriminator)
}

func (e *bedrockEvidence) mantlePart(part provider.StreamPart) provider.StreamPart {
	if part.APICallError != nil {
		part.APICallError = e.mantleError(part.APICallError)
		return part
	}
	switch part.Type {
	case provider.PartRaw:
		part.RawValue = e.mantleRaw(part.RawValue)
	case provider.PartFinish:
		e.mantleMetadata(part.ProviderMetadata)
	case provider.PartResponseMeta:
		part = e.streamPart(part)
	}
	return part
}

func (e *bedrockEvidence) mantleMetadata(metadata provider.ProviderMetadata) {
	for _, namespace := range []string{"openai", "azure"} {
		var object map[string]json.RawMessage
		if json.Unmarshal(metadata[namespace], &object) == nil && e.redactField(object, "responseId") {
			metadata[namespace], _ = json.Marshal(object)
		}
	}
}

type mantleDiagnostic struct {
	Type       string `json:"type"`
	Code       string `json:"code"`
	LegacyType string `json:"__type"`
}

func (d mantleDiagnostic) authFailure() bool {
	return bedrockAuthFailure(d.Type) || bedrockAuthFailure(d.Code) || bedrockAuthFailure(d.LegacyType)
}

type mantleEvent struct {
	mantleDiagnostic
	Error    json.RawMessage `json:"error"`
	Response json.RawMessage `json:"response"`
}

func decodeMantleEvent(raw []byte) mantleEvent {
	var event mantleEvent
	_ = json.Unmarshal(raw, &event)
	return event
}

func (event mantleEvent) authFailure() bool {
	if event.mantleDiagnostic.authFailure() {
		return true
	}
	var diagnostic mantleDiagnostic
	_ = json.Unmarshal(event.Error, &diagnostic)
	if diagnostic.authFailure() {
		return true
	}
	if event.Type != "response.failed" {
		return false
	}
	var response struct {
		Error mantleDiagnostic `json:"error"`
	}
	_ = json.Unmarshal(event.Response, &response)
	return response.Error.authFailure()
}

const mantleAuthDiagnostic = `{"message":"` + bedrockAuthErrorMessage + `"}`

func (e *bedrockEvidence) mantleRaw(raw json.RawMessage) json.RawMessage {
	if !jsontext.Value(raw).IsValid() {
		return raw
	}
	event := decodeMantleEvent(raw)
	if event.authFailure() {
		return json.RawMessage(mantleAuthDiagnostic)
	}
	hasError := len(event.Error) > 0 && string(event.Error) != "null"
	if event.Type == "error" || event.Type == "response.failed" || event.LegacyType != "" || hasError {
		return e.rawDiagnostic(raw)
	}
	if len(event.Response) == 0 {
		return raw
	}
	var response, object map[string]json.RawMessage
	if json.Unmarshal(event.Response, &response) != nil || !e.redactField(response, "id") || json.Unmarshal(raw, &object) != nil {
		return raw
	}
	object["response"], _ = json.Marshal(response)
	clean, _ := json.Marshal(object)
	return clean
}

func (e *bedrockEvidence) redactField(object map[string]json.RawMessage, name string) bool {
	var value string
	if json.Unmarshal(object[name], &value) != nil {
		return false
	}
	clean := e.text(value)
	if clean == value {
		return false
	}
	object[name], _ = json.Marshal(clean)
	return true
}
