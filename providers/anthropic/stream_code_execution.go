package anthropic

import (
	"encoding/json"
	"strings"
)

const (
	jsonWhitespace       = " \t\r\n"
	programmaticCallType = "programmatic-tool-call"
)

type codeExecutionInput struct {
	wireName string
	prefix   string
	input    strings.Builder
}

func (s *codeExecutionInput) append(delta string) string {
	if delta == "" {
		return ""
	}
	if s.input.Len() == 0 {
		if s.wireName == "code_execution" {
			if strings.HasPrefix(strings.TrimLeft(delta, jsonWhitespace), `{"code":`) {
				delta = prependCodeType(delta, programmaticCallType, ",")
			}
		} else {
			delta = s.prefix + delta
			object := strings.TrimLeft(delta, jsonWhitespace)
			if object == "" || object[0] == '{' && strings.TrimLeft(object[1:], jsonWhitespace) == "" {
				s.prefix = delta
				return ""
			}
			s.prefix = ""
			if object[0] == '{' {
				switch strings.TrimLeft(object[1:], jsonWhitespace)[0] {
				case '"':
					delta = prependCodeType(delta, s.wireName, ",")
				case '}':
					delta = prependCodeType(delta, s.wireName, "")
				}
			}
		}
	}
	s.input.WriteString(delta)
	return delta
}

func (s *codeExecutionInput) finish() (delta, input string) {
	if s.prefix != "" {
		return s.prefix, s.prefix
	}
	input = s.input.String()
	if input == "" {
		delta = s.append("{}")
		return delta, delta
	}
	if s.wireName == "code_execution" {
		input = completeProgrammaticInput(input)
	}
	return "", input
}

func completeProgrammaticInput(input string) string {
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(input), &fields) == nil {
		_, hasCode := fields["code"]
		_, hasType := fields["type"]
		if hasCode && !hasType {
			return prependCodeType(input, programmaticCallType, ",")
		}
	}
	return input
}

func prependCodeType(input, discriminator, separator string) string {
	afterBrace := len(input) - len(strings.TrimLeft(input, jsonWhitespace)) + 1
	return input[:afterBrace] + `"type": "` + discriminator + `"` + separator + input[afterBrace:]
}
