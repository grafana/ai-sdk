package responses

import (
	"encoding/base64"
	"encoding/json"
	"maps"
	"strings"
	"sync"

	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/provider"
)

const (
	envelopePrefix  = "gwr1."
	envelopeVersion = 1
	maxEnvelopeSize = 256 << 10

	featureReasoningDropped = "reasoning_replay_dropped"
)

// envelope is the opaque value returned in a reasoning item's
// encrypted_content. It lets the same provider and model take its own
// reasoning back, signature included, on a later turn.
type envelope struct {
	Version  int            `json:"v"`
	Provider string         `json:"p"`
	Model    string         `json:"m"`
	Parts    []envelopePart `json:"r"`
}

type envelopePart struct {
	Text string                     `json:"t,omitempty"`
	Meta map[string]json.RawMessage `json:"m,omitempty"`
}

// mergeMeta overlays provider metadata onto the part, merging objects that
// share a provider key so a signature delta joins its block's other metadata.
func (p *envelopePart) mergeMeta(meta provider.ProviderMetadata) {
	for key, raw := range meta {
		if p.Meta == nil {
			p.Meta = map[string]json.RawMessage{}
		}
		var next, prev map[string]json.RawMessage
		if json.Unmarshal(raw, &next) != nil || json.Unmarshal(p.Meta[key], &prev) != nil || prev == nil {
			p.Meta[key] = raw
			continue
		}
		maps.Copy(prev, next)
		merged, err := json.Marshal(prev)
		if err != nil {
			p.Meta[key] = raw
			continue
		}
		p.Meta[key] = merged
	}
}

// servedTarget remembers the target of the latest attempt. Attempts run one
// after another, so after a call it is the attempt that served the output.
type servedTarget struct {
	mu      sync.Mutex
	target  execution.Target
	set     bool
	dropped bool
}

func (s *servedTarget) record(t execution.Target) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.target, s.set = t, true
	s.mu.Unlock()
}

func (s *servedTarget) get() (execution.Target, bool) {
	if s == nil {
		return execution.Target{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.target, s.set
}

func (s *servedTarget) drop() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.dropped = true
	s.mu.Unlock()
}

func (s *servedTarget) wasDropped() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dropped
}

// seal encodes parts for the target, or returns nil when no part carries
// provider metadata, which means there is nothing a provider needs back.
func (s *servedTarget) seal(parts []envelopePart) *string {
	target, ok := s.get()
	if !ok {
		return nil
	}
	carries := false
	for _, p := range parts {
		carries = carries || len(p.Meta) > 0
	}
	if !carries {
		return nil
	}
	raw, err := json.Marshal(envelope{Version: envelopeVersion, Provider: string(target.Type), Model: target.ModelID, Parts: parts})
	if err != nil {
		return nil
	}
	value := envelopePrefix + base64.RawURLEncoding.EncodeToString(raw)
	if len(value) > maxEnvelopeSize {
		return nil
	}
	return &value
}

// openEnvelope decodes a value, reporting false for anything that is not a
// well formed envelope of this version within the size limit.
func openEnvelope(value string) (envelope, bool) {
	var e envelope
	if len(value) > maxEnvelopeSize || !strings.HasPrefix(value, envelopePrefix) {
		return e, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(value, envelopePrefix))
	if err != nil || decodeStrict(raw, &e) != nil || e.Version != envelopeVersion || e.Provider == "" || e.Model == "" || len(e.Parts) == 0 {
		return envelope{}, false
	}
	return e, true
}

// restore returns the envelope as prompt reasoning parts.
func (e envelope) restore() []provider.ContentPart {
	parts := make([]provider.ContentPart, 0, len(e.Parts))
	for _, p := range e.Parts {
		part := provider.ReasoningPart(p.Text)
		if len(p.Meta) > 0 {
			part.ProviderOptions = provider.ProviderOptions{}
			for key, raw := range p.Meta {
				part.ProviderOptions[key] = provider.RawProviderOption{Key: key, Raw: raw}
			}
		}
		parts = append(parts, part)
	}
	return parts
}

// restoreReplays inserts each replayed envelope ahead of the tool call that
// followed it, for the target it was produced by, and drops every other one.
func restoreReplays(r mappedRequest, target execution.Target, options provider.CallOptions) provider.CallOptions {
	if len(r.replays) == 0 {
		return options
	}
	prompt := make([]provider.Message, len(options.Prompt))
	copy(prompt, options.Prompt)
	for callID, env := range r.replays {
		if env.Provider != string(target.Type) || env.Model != target.ModelID {
			r.served.drop()
			continue
		}
		for i, m := range prompt {
			if m.Role != provider.RoleAssistant {
				continue
			}
			at := -1
			for j, part := range m.Content {
				if part.Type == provider.ContentPartTypeToolCall && part.ToolCallID == callID {
					at = j
				}
			}
			if at < 0 {
				continue
			}
			content := append([]provider.ContentPart{}, m.Content[:at]...)
			content = append(content, env.restore()...)
			content = append(content, m.Content[at:]...)
			prompt[i].Content = content
			break
		}
	}
	options.Prompt = prompt
	return options
}
