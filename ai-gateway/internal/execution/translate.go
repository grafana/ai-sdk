package execution

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/grafana/ai-sdk/fallback"
	"github.com/grafana/ai-sdk/provider"
)

// TargetType is the native protocol of one physical candidate.
type TargetType string

const (
	// TargetAnthropic is an Anthropic Messages candidate.
	TargetAnthropic TargetType = "anthropic"
	// TargetOpenAI is an OpenAI Responses candidate.
	TargetOpenAI TargetType = "openai"
	// TargetOpenAICompatible is an OpenAI-compatible Chat Completions candidate.
	TargetOpenAICompatible TargetType = "openai-compatible"
	// TargetBedrock is an Amazon Bedrock Converse candidate.
	TargetBedrock TargetType = "bedrock"
)

// Target identifies the physical candidate an attempt invokes.
type Target struct {
	Type TargetType
	// ProviderName is the provider name of an OpenAI-compatible candidate.
	// Its native option namespace is the part before the first ".", trimmed.
	// It is empty for other types.
	ProviderName string
	ModelID      string
}

// CompatibleNamespace returns the provider options key a translator writes for
// an OpenAI-compatible target: the provider name before the first ".", trimmed
// and written in camelCase, or "openaiCompatible" when the name is empty. The
// compatible provider reads that spelling without a deprecation warning, which
// it raises for the same name written with "-" or "_".
func (t Target) CompatibleNamespace() string {
	name, _, _ := strings.Cut(t.ProviderName, ".")
	var key strings.Builder
	upperNext := false
	for _, r := range strings.TrimSpace(name) {
		if r == '-' || r == '_' {
			upperNext = true
			continue
		}
		if upperNext && r >= 'a' && r <= 'z' {
			r -= 'a' - 'A'
		}
		key.WriteRune(r)
		upperNext = false
	}
	if key.Len() == 0 {
		return "openaiCompatible"
	}
	return key.String()
}

// Translator maps a call's options to one target's native options. It runs
// once per physical attempt on the attempt's own copy of the top-level maps
// and slices: provider options, headers, prompt, tools and stop sequences. The
// values inside them, such as a message's content, and the values behind
// pointer fields, such as the tool choice or the output-token limit, are shared
// with the caller and other attempts; a translator must replace them rather
// than mutate them. Translated
// options are re-checked by host policy and then by the target's native option
// validation.
type Translator func(Target, provider.CallOptions) (provider.CallOptions, error)

// ErrTranslation reports a translator that panicked or produced options that
// host policy refuses. It never carries option or header values, is classified
// as internal, and Gateway fallback chains do not retry it.
var ErrTranslation = errors.New("execution: option translation failed")

// FallbackDecider is the decider for Gateway fallback chains. It stops on
// [ErrTranslation] and otherwise applies [fallback.DefaultDecider].
func FallbackDecider(err error) bool {
	return !errors.Is(err, ErrTranslation) && fallback.DefaultDecider(err)
}

// CallOption configures one [Runtime.Call].
type CallOption func(*callConfig)

type callConfig struct {
	translator Translator
}

// WithTranslator makes translator available to every physical attempt of the
// call. A nil translator leaves options unchanged.
func WithTranslator(translator Translator) CallOption {
	return func(config *callConfig) { config.translator = translator }
}

type translatorKey struct{}

func withTranslator(ctx context.Context, translator Translator) context.Context {
	if translator == nil {
		return ctx
	}
	return context.WithValue(ctx, translatorKey{}, translator)
}

// Translate wraps one physical candidate so each attempt receives its call's
// translation for target. Without a translator in the call, options pass
// through unchanged. Hosts wrap every candidate once, at construction,
// directly outside its native option validation and inside fallback.
func Translate(model provider.LanguageModel, target Target) provider.LanguageModel {
	return translatedModel{LanguageModel: model, target: target}
}

type translatedModel struct {
	provider.LanguageModel
	target Target
}

func (m translatedModel) DoGenerate(ctx context.Context, options provider.CallOptions) (*provider.GenerateResult, error) {
	options, err := translate(ctx, m.target, options)
	if err != nil {
		return nil, err
	}
	return m.LanguageModel.DoGenerate(ctx, options)
}

func (m translatedModel) DoStream(ctx context.Context, options provider.CallOptions) (*provider.StreamResult, error) {
	options, err := translate(ctx, m.target, options)
	if err != nil {
		return nil, err
	}
	return m.LanguageModel.DoStream(ctx, options)
}

func translate(ctx context.Context, target Target, options provider.CallOptions) (provider.CallOptions, error) {
	translator, ok := ctx.Value(translatorKey{}).(Translator)
	if !ok {
		return options, nil
	}
	translated, err := safeTranslate(translator, target, CloneOptions(options))
	if err != nil {
		return provider.CallOptions{}, err
	}
	if !PolicyAllows(translated) {
		return provider.CallOptions{}, ErrTranslation
	}
	return translated, nil
}

// CloneOptions copies the top-level maps and slices of options: provider
// options, headers, prompt, tools and stop sequences. The values inside them,
// and the values behind pointer fields, stay shared.
func CloneOptions(options provider.CallOptions) provider.CallOptions {
	options.ProviderOptions = maps.Clone(options.ProviderOptions)
	options.Headers = maps.Clone(options.Headers)
	options.Prompt = slices.Clone(options.Prompt)
	options.Tools = slices.Clone(options.Tools)
	options.StopSequences = slices.Clone(options.StopSequences)
	return options
}

func safeTranslate(translator Translator, target Target, options provider.CallOptions) (translated provider.CallOptions, err error) {
	defer func() {
		if recover() != nil {
			translated, err = provider.CallOptions{}, ErrTranslation
		}
	}()
	return translator(target, options)
}
