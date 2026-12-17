package responses

import (
	"cmp"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/provider"
)

var errShortSealKey = errors.New("reasoning seal key is shorter than 32 bytes")

const (
	envelopePrefix  = "gwr1."
	envelopeVersion = 1
	maxEnvelopeSize = 256 << 10

	featureReasoningDropped = "reasoning_replay_dropped"
)

// MinSealKeyBytes is the shortest accepted reasoning seal key.
const MinSealKeyBytes = 32

// envelope is the sealed value returned in a reasoning item's
// encrypted_content. It lets the same provider and model take its own
// reasoning back, signature included, on a later turn. The value is
// authenticated encryption under a gateway key, so a caller can neither read
// the provider and model inside it nor build or change one.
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
	mu       sync.Mutex
	sealer   *sealer
	target   execution.Target
	set      bool
	dropped  bool
	rejected bool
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

// setDropped records whether the latest attempt dropped a replayed envelope.
func (s *servedTarget) setDropped(dropped bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.dropped = dropped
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

// sealer authenticates and encrypts envelopes with a gateway key.
type sealer struct{ aead cipher.AEAD }

// newSealer derives the envelope key from a gateway secret.
func newSealer(secret []byte) (*sealer, error) {
	if len(secret) < MinSealKeyBytes {
		return nil, errShortSealKey
	}
	key := sha256.Sum256(append([]byte(envelopePrefix), secret...))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &sealer{aead: aead}, nil
}

// newRandomSealer makes a key that lasts as long as the process. Values it
// issues do not open after a restart or on another replica.
func newRandomSealer() (*sealer, error) {
	secret := make([]byte, MinSealKeyBytes)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	return newSealer(secret)
}

// seal encodes parts for the target, or returns nil when no part carries
// provider metadata, which means there is nothing a provider needs back. A
// value over the size limit is not issued and is recorded as rejected.
func (s *servedTarget) seal(parts []envelopePart) *string {
	target, ok := s.get()
	if !ok || s.sealer == nil {
		return nil
	}
	carries := false
	for _, p := range parts {
		carries = carries || len(p.Meta) > 0
	}
	if !carries {
		return nil
	}
	value, ok := s.sealer.seal(envelope{Version: envelopeVersion, Provider: string(target.Type), Model: target.ModelID, Parts: parts})
	if !ok {
		s.reject()
		return nil
	}
	return &value
}

func (sl *sealer) seal(e envelope) (string, bool) {
	raw, err := json.Marshal(e)
	if err != nil || base64.RawURLEncoding.EncodedLen(len(raw)+sl.aead.NonceSize()+sl.aead.Overhead())+len(envelopePrefix) > maxEnvelopeSize {
		return "", false
	}
	nonce := make([]byte, sl.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", false
	}
	return envelopePrefix + base64.RawURLEncoding.EncodeToString(sl.aead.Seal(nonce, nonce, raw, []byte(envelopePrefix))), true
}

func (s *servedTarget) reject() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.rejected = true
	s.mu.Unlock()
}

func (s *servedTarget) wasRejected() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rejected
}

// open decrypts a value, reporting false for anything this gateway key did not
// issue, including a changed value, and for a value over the size limit.
func (sl *sealer) open(value string) (envelope, bool) {
	var e envelope
	if sl == nil || len(value) > maxEnvelopeSize || !strings.HasPrefix(value, envelopePrefix) {
		return e, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(value, envelopePrefix))
	if err != nil || len(raw) < sl.aead.NonceSize() {
		return e, false
	}
	plain, err := sl.aead.Open(nil, raw[:sl.aead.NonceSize()], raw[sl.aead.NonceSize():], []byte(envelopePrefix))
	if err != nil || decodeStrict(plain, &e) != nil || e.Version != envelopeVersion || e.Provider == "" || e.Model == "" || len(e.Parts) == 0 {
		return envelope{}, false
	}
	return e, true
}

// targetNamespaces names the provider option namespaces each target reads, and
// reasoningFields the only options in them that carry reasoning.
var (
	targetNamespaces = map[execution.TargetType][]string{
		execution.TargetAnthropic: {"anthropic"},
		execution.TargetBedrock:   {"amazonBedrock", "bedrock"},
		execution.TargetOpenAI:    {"openai"},
	}
	reasoningFields = map[string][]string{
		"anthropic":     {"signature", "redactedData"},
		"amazonBedrock": {"signature", "redactedData"},
		"bedrock":       {"signature", "redactedData"},
		"openai":        {"itemId", "reasoningEncryptedContent"},
	}
)

// restore returns the envelope as prompt reasoning parts for the target. Only
// the target's own namespaces and their reasoning fields are kept, so nothing
// else in a value reaches the provider.
func (e envelope) restore(target execution.Target) []provider.ContentPart {
	parts := make([]provider.ContentPart, 0, len(e.Parts))
	for _, p := range e.Parts {
		part := provider.ReasoningPart(p.Text)
		for _, namespace := range targetNamespaces[target.Type] {
			var fields map[string]json.RawMessage
			if json.Unmarshal(p.Meta[namespace], &fields) != nil {
				continue
			}
			kept := map[string]json.RawMessage{}
			for _, name := range reasoningFields[namespace] {
				if v, ok := fields[name]; ok {
					kept[name] = v
				}
			}
			raw, err := json.Marshal(kept)
			if len(kept) == 0 || err != nil {
				continue
			}
			if part.ProviderOptions == nil {
				part.ProviderOptions = provider.ProviderOptions{}
			}
			part.ProviderOptions[namespace] = provider.RawProviderOption{Key: namespace, Raw: raw}
		}
		parts = append(parts, part)
	}
	return parts
}

// replay is an envelope that preceded a tool call. back counts the assistant
// parts between the envelope and that call.
type replay struct {
	env  envelope
	back int
}

// restoreReplays puts each replayed envelope back where it was in the assistant
// turn, ahead of the parts that followed it, for the target it was produced by,
// and drops every other one. The drop flag describes the latest attempt only.
func restoreReplays(r mappedRequest, target execution.Target, options provider.CallOptions) provider.CallOptions {
	if len(r.replays) == 0 {
		return options
	}
	prompt := make([]provider.Message, len(options.Prompt))
	copy(prompt, options.Prompt)
	dropped := false
	defer func() { r.served.setDropped(dropped) }()

	type site struct {
		msg, at, seq int
		replay       replay
	}
	var sites []site
	for callID, replays := range r.replays {
		for seq, rp := range replays {
			if rp.env.Provider != string(target.Type) || rp.env.Model != target.ModelID {
				dropped = true
				continue
			}
			for i, m := range prompt {
				if m.Role != provider.RoleAssistant {
					continue
				}
				if at := slices.IndexFunc(m.Content, func(part provider.ContentPart) bool {
					return part.Type == provider.ContentPartTypeToolCall && part.ToolCallID == callID
				}); at >= 0 {
					sites = append(sites, site{msg: i, at: max(at-rp.back, 0), seq: seq, replay: rp})
					break
				}
			}
		}
	}
	// Insert from the end so an earlier insertion does not move a later one. At
	// one position the later envelope goes in first, so the earlier ends up first.
	slices.SortFunc(sites, func(a, b site) int {
		return cmp.Or(cmp.Compare(b.msg, a.msg), cmp.Compare(b.at, a.at), cmp.Compare(b.seq, a.seq))
	})
	for _, st := range sites {
		content := prompt[st.msg].Content
		restored := st.replay.env.restore(target)
		prompt[st.msg].Content = slices.Concat(content[:st.at], restored, content[st.at:])
	}
	options.Prompt = prompt
	return options
}
