package nativemodel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/internal/streamrecover"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/bedrock"
)

type bedrockEvidenceKey struct{}

type bedrockEvidence struct {
	secrets  []string
	replacer *strings.Replacer
}

func sensitiveBedrockHeader(name string) bool {
	switch name {
	case "authorization", "proxy-authorization", "x-amz-security-token", "x-amz-s3session-token", "x-amz-date", "x-amz-content-sha256", "x-amz-credential", "x-amz-signature", "x-amz-region-set":
		return true
	}
	return false
}

func (e *bedrockEvidence) add(values ...string) {
	for _, value := range values {
		if value == "" {
			continue
		}
		e.secrets = append(e.secrets, value, url.PathEscape(value), url.QueryEscape(value))
		escaped, _ := json.Marshal(value)
		e.secrets = append(e.secrets, string(escaped[1:len(escaped)-1]))
	}
}

func (e *bedrockEvidence) prepare() {
	slices.SortFunc(e.secrets, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	e.secrets = slices.Compact(e.secrets)
	pairs := make([]string, 0, 2*len(e.secrets))
	for _, secret := range e.secrets {
		pairs = append(pairs, secret, "[REDACTED]")
	}
	e.replacer = strings.NewReplacer(pairs...)
}

func (e *bedrockEvidence) onSigned(headers http.Header) {
	auth := headers.Get("Authorization")
	_, signature, _ := strings.Cut(auth, "Signature=")
	_, scope, _ := strings.Cut(auth, "Credential=")
	accessKey, _, _ := strings.Cut(scope, "/")
	for key, values := range headers {
		if sensitiveBedrockHeader(strings.ToLower(key)) {
			e.add(values...)
		}
	}
	e.add(accessKey, signature)
	e.prepare()
}

func (e *bedrockEvidence) text(value string) string {
	if len(e.secrets) == 0 {
		return value
	}
	if e.replacer == nil {
		e.prepare()
	}
	value = e.replacer.Replace(value)
	for _, secret := range e.secrets {
		if strings.Contains(value, secret) {
			return ""
		}
	}
	return value
}

func (e *bedrockEvidence) headers(headers map[string]string) map[string]string {
	if headers == nil {
		return nil
	}
	clean := make(map[string]string, len(headers))
	for name, value := range headers {
		if !sensitiveBedrockHeader(strings.ToLower(name)) {
			clean[e.text(name)] = e.text(value)
		}
	}
	return clean
}

func (e *bedrockEvidence) streamPart(part provider.StreamPart) provider.StreamPart {
	if part.APICallError != nil {
		part.APICallError = e.projectError(part.APICallError, "")
	}
	if part.Type == provider.PartResponseMeta {
		part.ResponseID = e.text(part.ResponseID)
		part.ResponseHeaders = e.headers(part.ResponseHeaders)
	}
	return part
}

func protectBedrockException(ctx context.Context, exception string, api *provider.APICallError, raw json.RawMessage) (*provider.APICallError, json.RawMessage) {
	e, ok := ctx.Value(bedrockEvidenceKey{}).(*bedrockEvidence)
	if !ok {
		return api, raw
	}
	if bedrockAuthFailure(exception) {
		if len(raw) > 0 {
			raw = json.RawMessage(`{"message":"bedrock: AWS authentication failed"}`)
		}
		return bedrockAuthError(api), raw
	}
	return e.projectError(api, exception), e.rawDiagnostic(raw)
}

func (e *bedrockEvidence) rawDiagnostic(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	if !json.Valid(raw) {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil
	}
	encoded, _ := json.Marshal(e.diagnosticValue(value))
	return encoded
}

func (e *bedrockEvidence) diagnosticValue(value any) any {
	switch value := value.(type) {
	case string:
		return e.text(value)
	case json.Number:
		if e.text(string(value)) != string(value) {
			return "[REDACTED]"
		}
	case []any:
		for i, child := range value {
			value[i] = e.diagnosticValue(child)
		}
	case map[string]any:
		for key, child := range value {
			if e.text(key) != key || sensitiveBedrockHeader(strings.ToLower(key)) {
				delete(value, key)
			} else {
				value[key] = e.diagnosticValue(child)
			}
		}
	}
	return value
}

func (e *bedrockEvidence) failure(err error) error {
	var api *provider.APICallError
	if errors.As(err, &api) {
		return e.apiError(api)
	}
	return err
}

func (e *bedrockEvidence) apiError(api *provider.APICallError) *provider.APICallError {
	if api.Unwrap() != nil {
		return e.projectError(api, "")
	}
	discriminator := bedrock.HTTPErrorType(api.ResponseHeaders, []byte(api.ResponseBody))
	if isBedrockAuthError(api, discriminator) {
		return bedrockAuthError(api)
	}
	return e.projectError(api, discriminator)
}

func (e *bedrockEvidence) projectError(api *provider.APICallError, discriminator string) *provider.APICallError {
	opts := provider.APICallErrorOptions{StatusCode: api.StatusCode, IsRetryable: &api.IsRetryable}
	for _, sentinel := range []error{context.Canceled, context.DeadlineExceeded, provider.ErrUnsupportedFunctionality, streamrecover.ErrPanic} {
		if errors.Is(api, sentinel) {
			opts.Cause = sentinel
			break
		}
	}
	if summary := execution.Summary(api); summary != nil {
		if summary.Type == "" {
			summary.Type = discriminator
		}
		opts.Message = e.text(summary.Message)
		var code json.RawMessage
		if len(summary.Code) != 0 {
			candidate := e.text(string(summary.Code))
			if json.Valid([]byte(candidate)) {
				code = json.RawMessage(candidate)
			}
		}
		if summary.Type != "" || code != nil {
			opts.Data, _ = json.Marshal(struct {
				Message string          `json:"message,omitempty"`
				Type    string          `json:"type,omitempty"`
				Code    json.RawMessage `json:"code,omitempty"`
			}{opts.Message, e.text(summary.Type), code})
		}
	}
	return provider.NewAPICallError(opts)
}

const bedrockAuthErrorMessage = "bedrock: AWS authentication failed"

func bedrockAuthError(api *provider.APICallError) *provider.APICallError {
	return provider.NewAPICallError(provider.APICallErrorOptions{
		Message: bedrockAuthErrorMessage, StatusCode: api.StatusCode, IsRetryable: &api.IsRetryable,
	})
}

func isBedrockAuthError(api *provider.APICallError, discriminator string) bool {
	if api.StatusCode == http.StatusUnauthorized || bedrockAuthFailure(discriminator) {
		return true
	}
	if summary := execution.Summary(api); summary != nil {
		var code string
		_ = json.Unmarshal(summary.Code, &code)
		return bedrockAuthFailure(summary.Type) || bedrockAuthFailure(code)
	}
	return false
}

func bedrockAuthFailure(value string) bool {
	value, _, _ = strings.Cut(value, ":")
	if _, local, ok := strings.Cut(value, "#"); ok {
		value = local
	}
	switch strings.ToLower(value) {
	case "unrecognizedclientexception", "incompletesignature", "invalidsignatureexception", "invalidclienttokenid", "expiredtokenexception", "expiredtoken", "missingauthenticationtokenexception", "signaturedoesnotmatch":
		return true
	}
	return false
}
