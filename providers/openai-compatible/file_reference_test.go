package openaicompatible

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUserFileReferences_Request(t *testing.T) {
	tests := []struct{ name, providerName, reference, wantID string }{
		{"configured namespace", "custom-provider.chat", `{"custom-provider":"file-123","customProvider":"wrong","openai":"other"}`, "file-123"},
		{"trimmed first segment", " custom-provider .chat.extra", `{"custom-provider":"file-123"," custom-provider ":"wrong"}`, "file-123"},
		{"case preserved", "Custom-Provider.chat", `{"Custom-Provider":"file-123","custom-provider":"wrong"}`, "file-123"},
		{"underscore preserved", "custom_provider.chat", `{"custom_provider":"file-123","customProvider":"wrong"}`, "file-123"},
		{"default namespace", "", `{"openai-compatible":"file-123","openaiCompatible":"wrong"}`, "file-123"},
		{"empty ID", "custom-provider.chat", `{"custom-provider":""}`, ""},
		{"opaque ID", "custom-provider.chat", `{"custom-provider":"  file-☃/\"\\\n  "}`, "  file-☃/\"\\\n  "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, mediaType := range []string{"application/pdf", "image/png", "audio/wav", "text/plain", "video/mp4", "image/*", "application/zip", ""} {
				t.Run(mediaType, func(t *testing.T) {
					part := provider.FilePart(mediaType, provider.ReferenceDataContent(json.RawMessage(tc.reference)))
					filename := "ignored.pdf"
					part.Filename = &filename
					wantID, err := json.Marshal(tc.wantID)
					require.NoError(t, err)
					checkFileRequest(t, tc.providerName, []provider.Message{provider.NewUserMessage(part)},
						`[{"role":"user","content":[{"type":"file","file":{"file_id":`+string(wantID)+`}}]}]`, "")
				})
			}
		})
	}
}

func TestUserFileReferences_Invalid(t *testing.T) {
	tests := []struct {
		name, reference, wantError string
		conflict                   bool
	}{
		{name: "missing namespace", reference: `{"other":"file-other"}`, wantError: `no file reference for provider "custom-provider"`},
		{name: "empty object", reference: `{}`, wantError: `no file reference for provider "custom-provider"`},
		{name: "camel case is not an alias", reference: `{"customProvider":"file-123"}`, wantError: `no file reference for provider "custom-provider"`},
		{name: "full name is not an alias", reference: `{"custom-provider.chat":"file-123"}`, wantError: `no file reference for provider "custom-provider"`},
		{name: "case is not normalized", reference: `{"Custom-Provider":"file-123"}`, wantError: `no file reference for provider "custom-provider"`},
		{name: "key whitespace is not trimmed", reference: `{" custom-provider ":"file-123"}`, wantError: `no file reference for provider "custom-provider"`},
		{name: "null reference", reference: `null`, wantError: "invalid file input"},
		{name: "array reference", reference: `[]`, wantError: "invalid file input"},
		{name: "malformed reference", reference: `{`, wantError: "invalid file input"},
		{name: "null identifier", reference: `{"custom-provider":null}`, wantError: "invalid file input"},
		{name: "numeric identifier", reference: `{"custom-provider":123}`, wantError: "invalid file input"},
		{name: "reserved type member", reference: `{"type":"file-123","custom-provider":"file-123"}`, wantError: "invalid file input"},
		{name: "conflicting data arm", reference: `{"custom-provider":"file-123"}`, conflict: true, wantError: "invalid file input"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data := provider.ReferenceDataContent(json.RawMessage(tc.reference))
			if tc.conflict {
				data.URL = "https://example.com/image.png"
			}
			checkFileRequest(t, "custom-provider.chat", []provider.Message{provider.NewUserMessage(provider.FilePart("image/png", data))}, "", tc.wantError)
		})
	}
}

func TestUserFileReferences_MixedContentMetadata(t *testing.T) {
	reference := provider.FilePart("image/png", provider.ReferenceDataContent(json.RawMessage(`{"custom-provider":"file-123"}`)))
	reference.ProviderOptions = provider.ProviderOptions{
		"openaiCompatible": provider.RawProviderOption{Key: "openaiCompatible", Raw: json.RawMessage(`{"customOption":{"keep":true}}`)},
		"custom-provider":  provider.RawProviderOption{Key: "custom-provider", Raw: json.RawMessage(`{"ignored":true}`)},
	}
	text := provider.TextPart("before")
	text.ProviderOptions = provider.ProviderOptions{"openaiCompatible": provider.RawProviderOption{Key: "openaiCompatible", Raw: json.RawMessage(`{"tag":"text"}`)}}
	message := provider.NewUserMessage(text, reference,
		provider.FilePart("application/pdf", provider.Base64DataContent("")),
		provider.FilePart("image/png", provider.URLDataContent("https://example.com/image.png")),
		provider.FilePart("image/png", provider.BytesDataContent([]byte{1, 2})),
		provider.FilePart("text/plain", provider.URLDataContent("https://example.com/text.txt")),
		provider.TextPart("after"))
	message.ProviderOptions = provider.ProviderOptions{"openaiCompatible": provider.RawProviderOption{Key: "openaiCompatible", Raw: json.RawMessage(`{"tag":"message"}`)}}
	checkFileRequest(t, "custom-provider.chat", []provider.Message{message}, `[{"role":"user","tag":"message","content":[
  {"type":"text","text":"before","tag":"text"},
  {"type":"file","file":{"file_id":"file-123"},"customOption":{"keep":true}},
  {"type":"file","file":{"filename":"document.pdf","file_data":"data:application/pdf;base64,"}},
  {"type":"image_url","image_url":{"url":"https://example.com/image.png"}},
  {"type":"image_url","image_url":{"url":"data:image/png;base64,AQI="}},
  {"type":"text","text":"https://example.com/text.txt"},
  {"type":"text","text":"after"}
 ]}]`, "")
	t.Run("part metadata overrides generated file", func(t *testing.T) {
		part := reference
		part.ProviderOptions = provider.ProviderOptions{"openaiCompatible": provider.RawProviderOption{Key: "openaiCompatible", Raw: json.RawMessage(`{"file":{"file_id":"override"}}`)}}
		checkFileRequest(t, "custom-provider.chat", []provider.Message{provider.NewUserMessage(part)}, `[{"role":"user","content":[{"type":"file","file":{"file_id":"override"}}]}]`, "")
	})
}

func TestFileDataURLRequest(t *testing.T) {
	for _, tc := range []struct {
		name, url, mediaType, wantPart, wantError string
	}{
		{
			name: "percent encoded text", url: "data:text/plain;charset=utf-8,A+B,%C3%A9;tail ",
			wantPart: `{"type":"text","text":"A+B,é;tail "}`,
		},
		{
			name: "percent encoded text that looks like base64", url: "data:text/plain;base64=no,SGVsbG8=",
			wantPart: `{"type":"text","text":"SGVsbG8="}`,
		},
		{
			name: "escaped base64 audio", url: "DATA:Audio/WAV;name=clip;BASE64,%2Bw%3D%3D",
			mediaType: "audio/*", wantPart: `{"type":"input_audio","input_audio":{"data":"+w==","format":"wav"}}`,
		},
		{
			name: "percent encoded PDF", url: "data:application/pdf,%25PDF-1.4",
			mediaType: "application", wantPart: `{"type":"file","file":{"filename":"document.pdf","file_data":"data:application/pdf;base64,JVBERi0xLjQ="}}`,
		},
		{
			name: "base64 PDF", url: "data:application/pdf;base64,JVBERi0xLjQ=",
			wantPart: `{"type":"file","file":{"filename":"document.pdf","file_data":"data:application/pdf;base64,JVBERi0xLjQ="}}`,
		},
		{
			name: "ordinary image URL", url: "https://cdn.example.com/a.png?param=%2b",
			mediaType: "image/png", wantPart: `{"type":"image_url","image_url":{"url":"https://cdn.example.com/a.png?param=%2b"}}`,
		},
		{name: "remote audio unsupported", url: "https://cdn.example.com/a.wav", mediaType: "audio/wav", wantError: "audio file URL parts are not supported"},
		{
			name: "loose header parameters remain accepted", url: "data:application/pdf;broken,%25PDF",
			wantPart: `{"type":"file","file":{"filename":"document.pdf","file_data":"data:application/pdf;base64,JVBERg=="}}`,
		},
		{
			name: "image data URL passes through", url: "data:image/svg+xml;charset=utf-8,%3Csvg%3E,A+B",
			mediaType: "image/*", wantPart: `{"type":"image_url","image_url":{"url":"data:image/svg+xml;charset=utf-8,%3Csvg%3E,A+B"}}`,
		},
		{
			name: "image URL escapes are not validated", url: "DATA:image/png;BASE64,%GG",
			mediaType: "image/png", wantPart: `{"type":"image_url","image_url":{"url":"DATA:image/png;BASE64,%GG"}}`,
		},
		{
			name: "legacy wildcard image is sniffed before passthrough", url: "data:image/*;base64,iVBORw0KGgo=",
			wantPart: `{"type":"image_url","image_url":{"url":"data:image/*;base64,iVBORw0KGgo="}}`,
		},
		{
			name: "legacy wildcard image without signature", url: "data:image/*;base64,AAAA",
			wantError: "could not be auto-detected",
		},
		{
			name: "legacy marked binary payload with malformed escape", url: "data:audio/wav;base64,AQ%GG",
			wantPart: `{"type":"input_audio","input_audio":{"data":"AQ%GG","format":"wav"}}`,
		},
		{name: "unsupported audio before payload decode", url: "data:audio/ogg,%GG", wantError: "unsupported audio media type"},
		{name: "unsupported document before payload decode", url: "data:application/json,%GG", wantError: "unsupported file media type"},
		{name: "missing media type", url: "data:;base64,YQ==", mediaType: "image/png", wantError: "invalid data URL"},
		{name: "empty image", url: "data:image/png,", mediaType: "image/png", wantError: "invalid data URL"},
		{name: "missing comma", url: "data:application/pdf;base64", wantError: "invalid data URL"},
		{name: "malformed escape", url: "data:text/plain,%GG", wantError: "invalid data URL"},
		{name: "empty base64", url: "data:application/pdf;base64,", wantError: "invalid data URL"},
		{name: "empty percent data", url: "data:application/pdf,", wantError: "invalid data URL"},
		{name: "whitespace-only payload", url: "data:text/plain, ", wantError: "invalid data URL"},
		{name: "ordinary PDF URL unsupported", url: "https://cdn.example.com/a.pdf", mediaType: "application/pdf", wantError: "PDF file URL parts are not supported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prompt := []provider.Message{provider.NewUserMessage(provider.FilePart(tc.mediaType, provider.URLDataContent(tc.url)))}
			checkFileRequest(t, "", prompt, `[{"role":"user","content":[`+tc.wantPart+`]}]`, tc.wantError)
		})
	}
}

func TestIncompleteImageDataURLRequest(t *testing.T) {
	for _, header := range []string{"image", "image/*"} {
		t.Run(header, func(t *testing.T) {
			for _, tc := range []struct {
				name, suffix, wantError string
			}{
				{"unmarked base64-looking text", ",iVBORw0KGgo=", "could not be auto-detected"},
				{"base64 parameter is not a marker", ";base64=yes,iVBORw0KGgo=", "could not be auto-detected"},
				{"nonterminal base64 is not a marker", ";base64;name=preview,iVBORw0KGgo=", "could not be auto-detected"},
				{"percent-encoded PNG", ",%89PNG%0D%0A%1A%0A+", ""},
				{"marked base64 PNG", ";base64,iVBORw0KGgo=", ""},
				{"marked escaped base64 with literal plus", ";BASE64,/9g+%2BAE%3D", ""},
				{"marked image after ID3 tag", ";base64,SUQzBAAAAAAADAAAAAAAAAAAAAAAAIlQTkcNChoK", ""},
				{"escaped base64 line breaks at cutoff", ";base64,R0lG%0AODlh%0AAQAB%0AAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7", ""},
				{"base64 line breaks preserve raw decoding at cutoff", ";base64," + strings.Repeat("\n", 18) + "iVBORw0KGgo=", ""},
				{"invalid symbol at base64 cutoff", ";base64," + strings.Repeat("%0A", 15) + "iVBORw0K!rest", "could not be auto-detected"},
				{"base64 symbol after terminal padding at cutoff", ";base64," + strings.Repeat("%0A", 11) + "iVBORw0KGgo=AAAA", "could not be auto-detected"},
				{"malformed escape in prefix", ",%89PNG%XX", "could not be auto-detected"},
				{"malformed escape during ID3 rescan", ",ID3%04%00%00%00%00%00%00AAAAAAAA%XX", "could not be auto-detected"},
				{"suffix outside sniff window is not validated", ",%89PNG" + strings.Repeat("%41", 32) + "%XX", ""},
				{"marked suffix outside sniff window is not validated", ";base64,iVBORw0KGgoAAAAA" + strings.Repeat("A", 32) + "%XX", ""},
			} {
				t.Run(tc.name, func(t *testing.T) {
					rawURL := "data:" + header + tc.suffix
					part := provider.FilePart("image/png", provider.URLDataContent(rawURL))
					want := `[{"role":"user","content":[{"type":"image_url","image_url":{"url":` + strconv.Quote(rawURL) + `}}]}]`
					checkFileRequest(t, "", []provider.Message{provider.NewUserMessage(part)}, want, tc.wantError)
				})
			}
		})
	}
}

func checkFileRequest(t *testing.T, providerName string, prompt []provider.Message, wantMessages, wantError string, extraOpts ...Option) {
	t.Helper()
	for _, streaming := range []bool{false, true} {
		name := "generate"
		if streaming {
			name = "stream"
		}
		t.Run(name, func(t *testing.T) {
			before, err := json.Marshal(prompt)
			if wantError == "" {
				require.NoError(t, err)
			}
			var got []byte
			requests := 0
			client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				requests++
				assert.Equal(t, "https://example.com/v1/chat/completions", req.URL.String())
				var readErr error
				got, readErr = io.ReadAll(req.Body)
				require.NoError(t, readErr)
				body := `{"id":"test","model":"test-model","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`
				contentType := "application/json"
				if streaming {
					body = "data: " + `{"id":"test","model":"test-model","choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}` + "\n\ndata: [DONE]\n\n"
					contentType = "text/event-stream"
				}
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
			})}
			options := []Option{WithBaseURL("https://example.com/v1"), WithHTTPClient(client)}
			if providerName != "" {
				options = append(options, WithProviderName(providerName))
			}
			model := New("test-model", append(options, extraOpts...)...)
			var requestBody json.RawMessage
			if streaming {
				result, callErr := model.DoStream(context.Background(), provider.CallOptions{Prompt: prompt})
				err = callErr
				if result != nil {
					requestBody = result.Request.Body
					parts := collectStreamParts(result)
					assert.Empty(t, findParts(parts, provider.PartError))
					assert.Equal(t, provider.FinishReasonStop, findPart(parts, provider.PartFinish).FinishReason.Unified)
				}
			} else {
				result, callErr := model.DoGenerate(context.Background(), provider.CallOptions{Prompt: prompt})
				err = callErr
				if result != nil {
					requestBody = result.Request.Body
					assert.Equal(t, provider.FinishReasonStop, result.FinishReason.Unified)
				}
			}
			if wantError != "" {
				require.ErrorContains(t, err, wantError)
				assert.Zero(t, requests)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, 1, requests)
			wantBody := `{"model":"test-model","messages":` + wantMessages
			if streaming {
				wantBody += `,"stream":true`
			}
			wantBody += `}`
			assert.JSONEq(t, wantBody, string(got))
			assert.Equal(t, string(got), string(requestBody))
			after, err := json.Marshal(prompt)
			require.NoError(t, err)
			assert.Equal(t, string(before), string(after))
		})
	}
}
