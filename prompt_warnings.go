package aisdk

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/grafana/ai-sdk/provider"
)

func normalizeLegacyPromptContent(messages []provider.Message) ([]provider.Message, []provider.Warning) {
	prompt := slices.Clone(messages)
	var warnings []provider.Warning
	for messageIndex, message := range prompt {
		if message.Role != provider.RoleAssistant && message.Role != provider.RoleTool {
			continue
		}
		message.Content = slices.Clone(message.Content)
		for partIndex, part := range message.Content {
			if part.Type != provider.ContentPartTypeToolResult || part.Output == nil || part.Output.Type != provider.ToolOutputContent {
				continue
			}
			output := *part.Output
			output.Content = slices.Clone(output.Content)
			for itemIndex, item := range output.Content {
				var replacement string
				switch item.Type {
				case provider.ToolContentFileData:
					replacement = "{ type: 'data', data }"
				case provider.ToolContentFileURL:
					replacement = "{ type: 'url', url }"
				case provider.ToolContentFileReference:
					replacement = "{ type: 'reference', reference }"
				default:
					continue
				}
				warning := provider.Warning{
					Type:    provider.WarnDeprecated,
					Setting: fmt.Sprintf(`"tool-result" content of type "%s"`, item.Type),
					Message: fmt.Sprintf(`The "%s" type for tool result content is deprecated. Use the "file" type with mediaType and %s instead.`, item.Type, replacement),
				}
				if item.Type == provider.ToolContentFileURL && item.MediaType == "" {
					rawURL := ""
					if item.Data != nil {
						rawURL = item.Data.URL
					}
					item.MediaType = legacyToolURLMediaType(rawURL)
					inference := fmt.Sprintf("Inferred media type '%s' from URL.", item.MediaType)
					if item.MediaType == "application/octet-stream" {
						inference = "Unable to infer media type from URL. Defaulting to 'application/octet-stream'."
					}
					warning.Message = `A "file-url" tool result content part is missing a "mediaType". ` + inference + " " + warning.Message
				}
				warnings = append(warnings, warning)
				item.Type = provider.ToolContentFile
				output.Content[itemIndex] = item
			}
			part.Output = &output
			message.Content[partIndex] = part
		}
		prompt[messageIndex] = message
	}
	return prompt, warnings
}

func legacyToolURLMediaType(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil || !parsed.IsAbs() {
		return "application/octet-stream"
	}
	path := parsed.EscapedPath()
	extension := strings.ToLower(path[strings.LastIndex(path, ".")+1:])
	switch extension {
	case "jpg", "jpeg":
		return "image/jpeg"
	case "png", "gif", "webp", "avif", "heic", "bmp":
		return "image/" + extension
	case "svg":
		return "image/svg+xml"
	case "tiff", "tif":
		return "image/tiff"
	case "pdf":
		return "application/pdf"
	case "mp4", "webm":
		return "video/" + extension
	case "mp3":
		return "audio/mpeg"
	case "wav", "ogg":
		return "audio/" + extension
	default:
		return "application/octet-stream"
	}
}
