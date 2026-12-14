package openaicompatible

import (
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
