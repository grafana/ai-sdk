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
	wireName  string
	pending   string
	emitted   strings.Builder
	started   bool
	deferType bool
}

func (s *codeExecutionInput) append(delta string) string {
	if delta == "" {
		return ""
	}
	delta = s.pending + delta
	if !s.started {
		var ready bool
		delta, ready, s.deferType = codeExecutionPrefix(delta, s.wireName)
		if !ready {
			s.pending = delta
			return ""
		}
		s.started = true
	}
	s.pending = ""
	if s.deferType {
		if trimmed := strings.TrimRight(delta, jsonWhitespace); strings.HasSuffix(trimmed, "}") {
			end := len(trimmed) - 1
			s.pending, delta = delta[end:], delta[:end]
		}
	}
	s.emitted.WriteString(delta)
	return delta
}

func codeExecutionPrefix(input, wireName string) (delta string, ready, deferType bool) {
	object := strings.TrimLeft(input, jsonWhitespace)
	if object == "" {
		return input, false, false
	}
	if object[0] != '{' {
		return input, true, false
	}
	member := strings.TrimLeft(object[1:], jsonWhitespace)
	if member == "" {
		return input, false, false
	}
	discriminator := wireName
	comma := ","
	if wireName == "code_execution" {
		if member[0] == '}' {
			return input, true, false
		}
		const codeKey = `"code"`
		if strings.HasPrefix(member, codeKey) {
			rest := strings.TrimLeft(member[len(codeKey):], jsonWhitespace)
			if rest == "" {
				return input, false, false
			}
			if rest[0] != ':' {
				return input, true, false
			}
		} else {
			if strings.HasPrefix(codeKey, member) {
				return input, false, false
			}
			return input, true, true
		}
		discriminator = programmaticCallType
	} else {
		switch member[0] {
		case '}':
			comma = ""
		case '"':
		default:
			return input, true, false
		}
	}
	afterBrace := len(input) - len(object) + 1
	return input[:afterBrace] + `"type": "` + discriminator + `"` + comma + input[afterBrace:], true, false
}

func (s *codeExecutionInput) finish() (delta, input string) {
	delta = s.pending
	if s.deferType && strings.HasPrefix(delta, "}") {
		var fields map[string]json.RawMessage
		if json.Unmarshal([]byte(s.emitted.String()+delta), &fields) == nil {
			_, hasCode := fields["code"]
			_, hasType := fields["type"]
			if hasCode && !hasType {
				delta = `,"type": "` + programmaticCallType + `"` + delta
			}
		}
	}
	if s.emitted.Len() == 0 && delta == "" {
		delta, _, _ = codeExecutionPrefix("{}", s.wireName)
	}
	s.emitted.WriteString(delta)
	return delta, s.emitted.String()
}
