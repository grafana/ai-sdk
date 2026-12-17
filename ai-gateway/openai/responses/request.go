package responses

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/schema"
)

type itemType string
type partType string

const (
	itemMessage            itemType = "message"
	itemFunctionCall       itemType = "function_call"
	itemFunctionCallOutput itemType = "function_call_output"
	itemReasoning          itemType = "reasoning"
	itemWebSearchCall      itemType = "web_search_call"
	itemAdditionalTools    itemType = "additional_tools"

	partInputText   partType = "input_text"
	partOutputText  partType = "output_text"
	partInputImage  partType = "input_image"
	partSummaryText partType = "summary_text"

	toolFunction  = "function"
	toolNamespace = "namespace"
	toolWebSearch = "web_search"

	featureWebSearch = "web_search"

	formatText       = "text"
	formatJSONObject = "json_object"
	formatJSONSchema = "json_schema"
)

var namePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
var errRequest = errors.New("responses: invalid request")

// errClientMode marks a request in the Responses Lite shape, which the codec does not support.
var errClientMode = errors.New("responses: unsupported client mode")

// errStoreRequired marks a request whose store is absent or true.
var errStoreRequired = fmt.Errorf("%w: store must be false", errRequest)

type request struct {
	Model          string          `json:"model"`
	Input          json.RawMessage `json:"input"`
	Stream         *bool           `json:"stream"`
	Tools          []tool          `json:"tools"`
	ToolChoice     json.RawMessage `json:"tool_choice"`
	Parallel       *bool           `json:"parallel_tool_calls"`
	Reasoning      *reasoning      `json:"reasoning"`
	Text           *textConfig     `json:"text"`
	Store          *bool           `json:"store"`
	Include        []string        `json:"include"`
	PromptCacheKey *string         `json:"prompt_cache_key"`
	ClientMetadata json.RawMessage `json:"client_metadata"`

	MaxOutputTokens *int     `json:"max_output_tokens"`
	Temperature     *float64 `json:"temperature"`
	TopP            *float64 `json:"top_p"`
}

type reasoning struct {
	Effort  *provider.ReasoningEffort `json:"effort"`
	Summary *string                   `json:"summary"`
}

type textConfig struct {
	Format *struct {
		Type        string          `json:"type"`
		Name        string          `json:"name"`
		Description *string         `json:"description"`
		Schema      json.RawMessage `json:"schema"`
		Strict      *bool           `json:"strict"`
	} `json:"format"`
	Verbosity *string `json:"verbosity"`
}

type tool struct {
	Type         string          `json:"type"`
	Name         string          `json:"name"`
	Description  *string         `json:"description"`
	Parameters   json.RawMessage `json:"parameters"`
	Strict       *bool           `json:"strict"`
	DeferLoading *bool           `json:"defer_loading"`
	Tools        json.RawMessage `json:"tools"`

	ExternalWebAccess  *bool           `json:"external_web_access"`
	IndexedWebAccess   *bool           `json:"indexed_web_access"`
	Filters            json.RawMessage `json:"filters"`
	UserLocation       json.RawMessage `json:"user_location"`
	SearchContextSize  *string         `json:"search_context_size"`
	SearchContentTypes []string        `json:"search_content_types"`
}

// hasWebSearchFields reports whether a tool carries a field only web_search takes.
func (t tool) hasWebSearchFields() bool {
	return t.ExternalWebAccess != nil || t.IndexedWebAccess != nil || present(t.Filters) || present(t.UserLocation) || t.SearchContextSize != nil || t.SearchContentTypes != nil
}

// toolRef is the namespace and name a client declared for a flattened tool.
type toolRef struct{ namespace, name string }

type messageItem struct {
	Type    itemType        `json:"type"`
	ID      string          `json:"id"`
	Status  string          `json:"status"`
	Role    string          `json:"role"`
	Phase   *string         `json:"phase"`
	Content json.RawMessage `json:"content"`
}

type contentPart struct {
	Type        partType          `json:"type"`
	Text        *string           `json:"text"`
	ImageURL    *string           `json:"image_url"`
	Detail      *string           `json:"detail"`
	Annotations []json.RawMessage `json:"annotations"`
	Logprobs    []json.RawMessage `json:"logprobs"`
}

type webSearchCallItem struct {
	Type   itemType        `json:"type"`
	ID     string          `json:"id"`
	Status string          `json:"status"`
	Action json.RawMessage `json:"action"`
}

type functionCallItem struct {
	Type      itemType `json:"type"`
	ID        string   `json:"id"`
	Status    string   `json:"status"`
	CallID    string   `json:"call_id"`
	Name      string   `json:"name"`
	Namespace *string  `json:"namespace"`
	Arguments string   `json:"arguments"`
}

type functionCallOutputItem struct {
	Type   itemType        `json:"type"`
	ID     string          `json:"id"`
	Status string          `json:"status"`
	CallID string          `json:"call_id"`
	Output json.RawMessage `json:"output"`
}

type reasoningItem struct {
	Type             itemType          `json:"type"`
	ID               string            `json:"id"`
	Status           string            `json:"status"`
	Summary          []summaryPart     `json:"summary"`
	Content          []json.RawMessage `json:"content"`
	EncryptedContent *string           `json:"encrypted_content"`
}

type summaryPart struct {
	Type partType `json:"type"`
	Text string   `json:"text"`
}

type mappedRequest struct {
	request
	options          provider.CallOptions
	validator        *schema.CompiledSchema
	toolValidators   map[string]*schema.CompiledSchema
	topLevel         map[string]bool
	toolRefs         map[string]toolRef
	pairNames        map[toolRef]string
	unsupported      []string
	replays          map[string][]replay
	served           *servedTarget
	jsonOutput       bool
	strictOutput     bool
	reasoningSummary string
	verbosity        string
}

func decodeStrict(data []byte, dst any) error {
	if !present(data) {
		return errRequest
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return errRequest
	}
	if d.Decode(new(any)) != io.EOF {
		return errRequest
	}
	return nil
}

func present(raw json.RawMessage) bool {
	return len(raw) > 0 && !bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}
func boolValue(v *bool) bool { return v != nil && *v }
func ptr[T any](v T) *T      { return &v }

func jsonObject(raw []byte) bool {
	var object map[string]json.RawMessage
	return json.Unmarshal(raw, &object) == nil && object != nil
}

func oneOf(value string, allowed ...string) bool {
	for _, a := range allowed {
		if value == a {
			return true
		}
	}
	return false
}

func mapRequest(data []byte) (mappedRequest, error) { return mapRequestWith(data, nil) }

// refusesClientMode reports whether the body is a Responses Lite request,
// which carries an additional_tools input item. It looks only at the item
// types, so the refusal shows whatever else is wrong with the body.
func refusesClientMode(data []byte) bool {
	var body struct {
		Input json.RawMessage `json:"input"`
	}
	var items []struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(data, &body) != nil || json.Unmarshal(body.Input, &items) != nil {
		return false
	}
	return slices.ContainsFunc(items, func(item struct {
		Type string `json:"type"`
	}) bool {
		return itemType(item.Type) == itemAdditionalTools
	})
}

func mapRequestWith(data []byte, sl *sealer) (mappedRequest, error) {
	var r mappedRequest
	if refusesClientMode(data) {
		return r, errClientMode
	}
	if decodeStrict(data, &r.request) != nil || r.Model == "" || len(r.Model) > 256 || len(r.Tools) > 128 {
		return r, errRequest
	}
	if r.Store == nil || *r.Store {
		return r, errStoreRequired
	}
	if m := r.MaxOutputTokens; m != nil && (*m <= 0 || *m > 2147483647) {
		return r, errRequest
	}
	for _, v := range []struct {
		value     *float64
		low, high float64
	}{{r.Temperature, 0, 2}, {r.TopP, 0, 1}} {
		if v.value != nil && (*v.value < v.low || *v.value > v.high) {
			return r, errRequest
		}
	}
	r.options = provider.CallOptions{MaxOutputTokens: r.MaxOutputTokens, Temperature: r.Temperature, TopP: r.TopP}
	for _, include := range r.Include {
		if include != "reasoning.encrypted_content" {
			return r, errRequest
		}
	}
	if present(r.ClientMetadata) && !jsonObject(r.ClientMetadata) {
		return r, errRequest
	}
	if r.Reasoning != nil {
		if e := r.Reasoning.Effort; e != nil && !oneOf(string(*e), "none", "minimal", "low", "medium", "high", "xhigh") {
			return r, errRequest
		}
		if s := r.Reasoning.Summary; s != nil {
			if !oneOf(*s, "auto", "concise", "detailed") {
				return r, errRequest
			}
			r.reasoningSummary = *s
		}
		if r.Reasoning.Effort != nil {
			r.options.Reasoning = *r.Reasoning.Effort
		}
	}
	if err := r.mapTools(); err != nil {
		return r, err
	}
	r.served = &servedTarget{sealer: sl}
	prompt, err := r.mapInput()
	if err != nil {
		return r, err
	}
	r.options.Prompt = prompt
	if err := r.mapText(); err != nil {
		return r, err
	}
	return r, nil
}

func (r *mappedRequest) mapInput() ([]provider.Message, error) {
	raw, pairNames := r.Input, r.pairNames
	var text string
	if !present(raw) {
		return nil, errRequest
	}
	if json.Unmarshal(raw, &text) == nil {
		return []provider.Message{{Role: provider.RoleUser, Content: []provider.ContentPart{provider.TextPart(text)}}}, nil
	}
	var items []json.RawMessage
	if decodeStrict(raw, &items) != nil || len(items) == 0 || len(items) > 4096 {
		return nil, errRequest
	}
	var prompt []provider.Message
	calls := map[string]string{}
	answered := map[string]bool{}
	appendAssistant := func(part provider.ContentPart) {
		if n := len(prompt); n > 0 && prompt[n-1].Role == provider.RoleAssistant {
			prompt[n-1].Content = append(prompt[n-1].Content, part)
			return
		}
		prompt = append(prompt, provider.Message{Role: provider.RoleAssistant, Content: []provider.ContentPart{part}})
	}
	trailing := func() int {
		if n := len(prompt); n > 0 && prompt[n-1].Role == provider.RoleAssistant {
			return len(prompt[n-1].Content)
		}
		return 0
	}
	type pendingEnvelope struct {
		env envelope
		at  int
	}
	var pending []pendingEnvelope
	discard := func() {
		if len(pending) > 0 {
			r.noteUnsupported(featureReasoningDropped)
		}
		pending = nil
	}
	for _, rawItem := range items {
		var head struct {
			Type itemType `json:"type"`
		}
		if json.Unmarshal(rawItem, &head) != nil {
			return nil, errRequest
		}
		switch head.Type {
		case "", itemMessage:
			var m messageItem
			if decodeStrict(rawItem, &m) != nil {
				return nil, errRequest
			}
			message, err := mapMessage(m)
			if err != nil {
				return nil, err
			}
			if message.Role == provider.RoleAssistant {
				for _, part := range message.Content {
					appendAssistant(part)
				}
				continue
			}
			discard()
			prompt = append(prompt, message)
		case itemAdditionalTools:
			return nil, errClientMode
		case itemWebSearchCall:
			var w webSearchCallItem
			if decodeStrict(rawItem, &w) != nil {
				return nil, errRequest
			}
		case itemFunctionCall:
			var c functionCallItem
			if decodeStrict(rawItem, &c) != nil || c.CallID == "" || len(c.CallID) > 256 || calls[c.CallID] != "" || !namePattern.MatchString(c.Name) || !jsonObject([]byte(c.Arguments)) {
				return nil, errRequest
			}
			name := c.Name
			if c.Namespace != nil && *c.Namespace != "" {
				flat, ok := pairNames[toolRef{*c.Namespace, c.Name}]
				if !ok {
					return nil, errRequest
				}
				name = flat
			}
			calls[c.CallID] = name
			for _, p := range pending {
				if r.replays == nil {
					r.replays = map[string][]replay{}
				}
				r.replays[c.CallID] = append(r.replays[c.CallID], replay{env: p.env, back: trailing() - p.at})
			}
			pending = nil
			appendAssistant(provider.ToolCallPart(c.CallID, name, json.RawMessage(c.Arguments)))
		case itemFunctionCallOutput:
			var o functionCallOutputItem
			if decodeStrict(rawItem, &o) != nil {
				return nil, errRequest
			}
			output, ok := toolOutputText(o.Output)
			if !ok || calls[o.CallID] == "" || answered[o.CallID] {
				return nil, errRequest
			}
			answered[o.CallID] = true
			discard()
			result := provider.ToolResultPart(o.CallID, calls[o.CallID], &provider.ToolResultOutput{Type: provider.ToolOutputText, Text: output})
			if n := len(prompt); n > 0 && prompt[n-1].Role == provider.RoleTool {
				prompt[n-1].Content = append(prompt[n-1].Content, result)
			} else {
				prompt = append(prompt, provider.Message{Role: provider.RoleTool, Content: []provider.ContentPart{result}})
			}
		case itemReasoning:
			var reasoning reasoningItem
			if decodeStrict(rawItem, &reasoning) != nil {
				return nil, errRequest
			}
			for _, s := range reasoning.Summary {
				if s.Type != partSummaryText {
					return nil, errRequest
				}
			}
			if v := reasoning.EncryptedContent; v != nil && *v != "" {
				if env, ok := r.served.sealer.open(*v); ok {
					pending = append(pending, pendingEnvelope{env: env, at: trailing()})
				} else {
					r.noteUnsupported(featureReasoningDropped)
				}
			}
		default:
			return nil, errRequest
		}
	}
	discard()
	if len(answered) != len(calls) {
		return nil, errRequest
	}
	return prompt, nil
}

func mapMessage(m messageItem) (provider.Message, error) {
	var role provider.Role
	switch m.Role {
	case "system", "developer":
		role = provider.RoleSystem
	case "user":
		role = provider.RoleUser
	case "assistant":
		role = provider.RoleAssistant
	default:
		return provider.Message{}, errRequest
	}
	message := provider.Message{Role: role}
	var text string
	if !present(m.Content) {
		return message, errRequest
	}
	if json.Unmarshal(m.Content, &text) == nil {
		message.Content = []provider.ContentPart{provider.TextPart(text)}
		return message, nil
	}
	var parts []contentPart
	if decodeStrict(m.Content, &parts) != nil || len(parts) == 0 || len(parts) > 1024 {
		return message, errRequest
	}
	for _, p := range parts {
		var part provider.ContentPart
		switch {
		case p.Type == partInputText && role != provider.RoleAssistant && p.Text != nil && p.ImageURL == nil && p.Detail == nil && p.Annotations == nil && p.Logprobs == nil:
			part = provider.TextPart(*p.Text)
		case p.Type == partOutputText && role == provider.RoleAssistant && p.Text != nil && p.ImageURL == nil && p.Detail == nil && len(p.Annotations) == 0 && len(p.Logprobs) == 0:
			part = provider.TextPart(*p.Text)
		case p.Type == partInputImage && role == provider.RoleUser && p.Text == nil && p.ImageURL != nil && (p.Detail == nil || oneOf(*p.Detail, "auto", "low", "high", "original")) && p.Annotations == nil && p.Logprobs == nil:
			image, ok := imagePart(*p.ImageURL)
			if !ok {
				return message, errRequest
			}
			part = image
		default:
			return message, errRequest
		}
		if role == provider.RoleSystem && part.Type != provider.ContentPartTypeText {
			return message, errRequest
		}
		message.Content = append(message.Content, part)
	}
	if role == provider.RoleSystem {
		var joined strings.Builder
		for _, part := range message.Content {
			joined.WriteString(part.Text)
		}
		message.Content = []provider.ContentPart{provider.TextPart(joined.String())}
	}
	return message, nil
}

func imagePart(url string) (provider.ContentPart, bool) {
	if rest, ok := strings.CutPrefix(url, "data:"); ok {
		meta, data, ok := strings.Cut(rest, ",")
		mediaType, encoding, _ := strings.Cut(meta, ";")
		if !ok || encoding != "base64" || !strings.HasPrefix(mediaType, "image/") || data == "" {
			return provider.ContentPart{}, false
		}
		return provider.FilePart(mediaType, provider.Base64DataContent(data)), true
	}
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		return provider.ContentPart{}, false
	}
	return provider.FilePart("image/*", provider.URLDataContent(url)), true
}

func (r *mappedRequest) mapTools() error {
	r.toolValidators = map[string]*schema.CompiledSchema{}
	r.topLevel = map[string]bool{}
	r.toolRefs = map[string]toolRef{}
	r.pairNames = map[toolRef]string{}
	for _, t := range r.Tools {
		if t.Type == toolFunction {
			if !namePattern.MatchString(t.Name) || r.topLevel[t.Name] {
				return errRequest
			}
			r.topLevel[t.Name] = true
		}
	}
	for _, t := range r.Tools {
		switch t.Type {
		case toolFunction:
			if t.Tools != nil || t.hasWebSearchFields() {
				return errRequest
			}
			if err := r.addFunction(t, t.Name, toolRef{}); err != nil {
				return err
			}
		case toolNamespace:
			if !namePattern.MatchString(t.Name) || present(t.Parameters) || t.Strict != nil || t.DeferLoading != nil || t.hasWebSearchFields() {
				return errRequest
			}
			var nested []tool
			if decodeStrict(t.Tools, &nested) != nil || len(nested) == 0 {
				return errRequest
			}
			for _, n := range nested {
				if n.Type != toolFunction || !namePattern.MatchString(n.Name) || n.Tools != nil || n.hasWebSearchFields() {
					return errRequest
				}
				ref := toolRef{t.Name, n.Name}
				if _, dup := r.pairNames[ref]; dup {
					return errRequest
				}
				flat := r.flatName(ref)
				r.pairNames[ref] = flat
				r.toolRefs[flat] = ref
				if err := r.addFunction(n, flat, ref); err != nil {
					return err
				}
			}
		case toolWebSearch:
			if t.Name != "" || t.Description != nil || present(t.Parameters) || t.Strict != nil || t.DeferLoading != nil || t.Tools != nil {
				return errRequest
			}
			r.noteUnsupported(featureWebSearch)
		default:
			return errRequest
		}
	}
	if len(r.options.Tools) > 512 {
		return errRequest
	}
	if !present(r.ToolChoice) {
		if len(r.options.Tools) > 0 {
			r.options.ToolChoice = &provider.ToolChoice{Type: provider.ToolChoiceAuto}
		}
		return nil
	}
	var choice string
	if json.Unmarshal(r.ToolChoice, &choice) == nil {
		if !oneOf(choice, "auto", "none", "required") || (choice == "required" && len(r.options.Tools) == 0) {
			return errRequest
		}
		r.options.ToolChoice = &provider.ToolChoice{Type: provider.ToolChoiceType(choice)}
		return nil
	}
	var named struct {
		Type string `json:"type"`
		Name string `json:"name"`
	}
	if decodeStrict(r.ToolChoice, &named) != nil || named.Type != toolFunction || !r.topLevel[named.Name] {
		return errRequest
	}
	r.options.ToolChoice = &provider.ToolChoice{Type: provider.ToolChoiceTool, ToolName: named.Name}
	return nil
}

func (r *mappedRequest) noteUnsupported(feature string) {
	for _, f := range r.unsupported {
		if f == feature {
			return
		}
	}
	r.unsupported = append(r.unsupported, feature)
}

// addFunction registers one function tool under the provider-facing name.
func (r *mappedRequest) addFunction(t tool, providerName string, _ toolRef) error {
	parameters := t.Parameters
	if !present(parameters) {
		parameters = json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)
	}
	compiled, err := compileSchema(parameters)
	if err != nil {
		return errRequest
	}
	r.toolValidators[providerName] = compiled
	description := ""
	if t.Description != nil {
		description = *t.Description
	}
	r.options.Tools = append(r.options.Tools, provider.Tool{Type: provider.ToolTypeFunction, Name: providerName, Description: description, InputSchema: parameters, Strict: t.Strict})
	return nil
}

// flatName gives a namespaced function a provider tool name that is valid and
// unique among the names this request declares. A name that fits and is free
// is namespace__name; any other gets a short hash of the pair.
func (r *mappedRequest) flatName(ref toolRef) string {
	taken := func(name string) bool {
		_, namespaced := r.toolRefs[name]
		return namespaced || r.topLevel[name]
	}
	base := ref.namespace + "__" + ref.name
	if len(base) <= 64 && !taken(base) {
		return base
	}
	sum := sha256.Sum256([]byte(ref.namespace + "\x00" + ref.name))
	suffix := "_" + hex.EncodeToString(sum[:4])
	if len(base) > 64-len(suffix) {
		base = base[:64-len(suffix)]
	}
	name := base + suffix
	for i := 1; taken(name); i++ {
		tail := "_" + strconv.Itoa(i)
		if len(name)+len(tail) > 64 {
			name = name[:64-len(tail)]
		}
		name += tail
	}
	return name
}

func (r *mappedRequest) mapText() error {
	if r.Text == nil {
		return nil
	}
	if v := r.Text.Verbosity; v != nil {
		if !oneOf(*v, "low", "medium", "high") {
			return errRequest
		}
		r.verbosity = *v
	}
	f := r.Text.Format
	if f == nil {
		return nil
	}
	switch f.Type {
	case formatText, formatJSONObject:
		if f.Name != "" || f.Description != nil || present(f.Schema) || f.Strict != nil {
			return errRequest
		}
		r.jsonOutput = f.Type == formatJSONObject
		if r.jsonOutput {
			r.options.ResponseFormat = &provider.ResponseFormat{Type: provider.ResponseFormatJSON}
		}
	case formatJSONSchema:
		if !namePattern.MatchString(f.Name) {
			return errRequest
		}
		compiled, err := compileSchema(f.Schema)
		if err != nil {
			return errRequest
		}
		r.validator = compiled
		r.jsonOutput = true
		r.strictOutput = boolValue(f.Strict)
		r.options.ResponseFormat = &provider.ResponseFormat{Type: provider.ResponseFormatJSON, Name: ptr(f.Name), Schema: f.Schema}
		if f.Description != nil {
			r.options.ResponseFormat.Description = *f.Description
		}
	default:
		return errRequest
	}
	return nil
}

func compileSchema(raw json.RawMessage) (*schema.CompiledSchema, error) {
	if !jsonObject(raw) {
		return nil, errRequest
	}
	compiled, err := schema.CompileSelfContainedSchema(raw)
	if err != nil {
		return nil, errRequest
	}
	return compiled, nil
}

// toolOutputText reads a function_call_output value, a string or a list of
// input_text parts. It refuses every other part type.
func toolOutputText(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", false
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text, true
	}
	var parts []contentPart
	if decodeStrict(raw, &parts) != nil || len(parts) == 0 {
		return "", false
	}
	var b strings.Builder
	for _, p := range parts {
		if p.Type != partInputText || p.Text == nil {
			return "", false
		}
		b.WriteString(*p.Text)
	}
	return b.String(), true
}
