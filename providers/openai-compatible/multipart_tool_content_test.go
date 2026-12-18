package openaicompatible

import (
	"encoding/json"
	"testing"

	"github.com/grafana/ai-sdk/provider"
)

func TestMultipartToolContent_RawTextBytesAndURL(t *testing.T) {
	output := provider.ToolResultOutput{
		Type: provider.ToolOutputContent,
		Content: []provider.ToolResultContentValue{
			{Type: provider.ToolContentFile, MediaType: "text/plain", Data: new(provider.BytesDataContent([]byte{0xef, 0xbb, 0xbf, 'x', 0xe2, 0x82}))},
			{Type: provider.ToolContentFile, MediaType: "text/plain", Data: new(provider.URLDataContent("https://example.com"))},
			{Type: provider.ToolContentFile, MediaType: "image/png", Data: new(provider.URLDataContent("https://EXAMPLE.com/a.png"))},
			{Type: provider.ToolContentFile, MediaType: "video/mp4", Data: new(provider.URLDataContent("https://EXAMPLE.com/a.mp4"))},
		},
	}
	prompt := []provider.Message{provider.NewToolMessage(provider.ToolResultPart("multi", "lookup", &output))}
	checkFileRequest(t, "", prompt, `[{"role":"tool","tool_call_id":"multi","content":[
		{"type":"text","text":"x�"},
		{"type":"text","text":"https://example.com"},
		{"type":"image_url","image_url":{"url":"https://EXAMPLE.com/a.png"}},
		{"type":"video_url","video_url":{"url":"https://EXAMPLE.com/a.mp4"}}
	]}]`, "", WithMultipartToolContent(true))
}

func TestMultipartToolContent_GoFileAliases(t *testing.T) {
	for _, tc := range []struct {
		kind      provider.ToolResultContentType
		mediaType string
		data      provider.DataContent
		wantPart  string
	}{
		{provider.ToolContentFileData, "image/png", provider.Base64DataContent("iVBORw0KGgo="), `{"type":"image_url","image_url":{"url":"data:image/png;base64,iVBORw0KGgo="}}`},
		{provider.ToolContentFileURL, "image/png", provider.URLDataContent("https://example.com/a.png"), `{"type":"image_url","image_url":{"url":"https://example.com/a.png"}}`},
		{provider.ToolContentFileReference, "application/pdf", provider.ReferenceDataContent(json.RawMessage(`{"vendor":"file-1"}`)), `{"type":"file","file":{"file_id":"file-1"}}`},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			output := &provider.ToolResultOutput{
				Type: provider.ToolOutputContent,
				Content: []provider.ToolResultContentValue{{
					Type: tc.kind, MediaType: tc.mediaType, Data: &tc.data,
				}},
			}
			prompt := []provider.Message{provider.NewToolMessage(provider.ToolResultPart("multi", "lookup", output))}
			checkFileRequest(t, "vendor.chat", prompt, `[{"role":"tool","tool_call_id":"multi","content":[`+tc.wantPart+`]}]`, "", WithMultipartToolContent(true))
		})
	}
}
