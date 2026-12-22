package aisdk

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/grafana/ai-sdk/internal/ecmascript"
	"github.com/grafana/ai-sdk/provider"
)

const defaultSmoothStreamDelay = 10 * time.Millisecond

// ChunkDetector returns a complete, nonempty prefix of buffered text or false
// if more text is needed. It can use a regular expression or a segmenter.
type ChunkDetector func(buffer string) (prefix string, found bool)

// SmoothStreamOption configures a SmoothStream transform.
type SmoothStreamOption func(*smoothStreamConfig)

type smoothStreamConfig struct {
	delay  time.Duration
	detect ChunkDetector
}

// WithSmoothStreamDelay changes the delay between chunks. A nonpositive delay disables pacing.
func WithSmoothStreamDelay(delay time.Duration) SmoothStreamOption {
	return func(cfg *smoothStreamConfig) { cfg.delay = delay }
}

// WithSmoothStreamChunkDetector changes how complete chunks are found. Use
// SmoothStreamLineChunks for line chunking. A nil detector leaves the default.
func WithSmoothStreamChunkDetector(detect ChunkDetector) SmoothStreamOption {
	return func(cfg *smoothStreamConfig) {
		if detect != nil {
			cfg.detect = detect
		}
	}
}

// SmoothStreamLineChunks detects text through the first run of newlines.
func SmoothStreamLineChunks(buffer string) (string, bool) {
	i := strings.IndexByte(buffer, '\n')
	if i < 0 {
		return "", false
	}
	for i < len(buffer) && buffer[i] == '\n' {
		i++
	}
	return buffer[:i], true
}

// SmoothStream splits text and reasoning deltas on word boundaries by default,
// waiting 10 ms after each complete chunk. It preserves assembled content.
func SmoothStream(opts ...SmoothStreamOption) StreamTextTransform {
	cfg := smoothStreamConfig{delay: defaultSmoothStreamDelay, detect: smoothStreamWordChunks}
	for _, opt := range opts {
		opt(&cfg)
	}
	return func(StreamTextTransformOptions) StreamTextTransformer {
		var buffer smoothBuffer
		return StreamTextTransformer{
			Transform: func(ctx context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
				var delta smoothBuffer
				switch p := part.(type) {
				case StreamPing:
					emit(p)
					return nil
				case StreamTextDelta:
					delta = smoothBuffer{id: p.ID, text: p.Text, metadata: p.ProviderMetadata}
				case StreamReasoningDelta:
					delta = smoothBuffer{id: p.ID, text: p.Text, metadata: p.ProviderMetadata, reasoning: true}
				default:
					buffer.flush(emit)
					emit(part)
					return nil
				}
				if delta.text == "" && delta.metadata != nil {
					buffer.flush(emit)
					emit(part)
					return nil
				}
				if buffer.text != "" && (buffer.id != delta.id || buffer.reasoning != delta.reasoning || buffer.metadata != nil || delta.metadata != nil) {
					buffer.flush(emit)
				}
				delta.text = buffer.text + delta.text
				buffer = delta
				for buffer.text != "" {
					chunk, ok := cfg.detect(buffer.text)
					if !ok {
						break
					}
					if chunk == "" || !strings.HasPrefix(buffer.text, chunk) {
						return errors.New("aisdk: smoothing chunk detector must return a nonempty prefix")
					}
					emit(buffer.part(chunk))
					buffer.text = buffer.text[len(chunk):]
					if err := waitSmoothStream(ctx, cfg.delay); err != nil {
						return err
					}
				}
				if buffer.text == "" {
					buffer.metadata = nil
				}
				return nil
			},
			Flush: func(_ context.Context, emit func(TextStreamPart)) error {
				buffer.flush(emit)
				return nil
			},
		}
	}
}

type smoothBuffer struct {
	id        string
	text      string
	metadata  provider.ProviderMetadata
	reasoning bool
}

func (b *smoothBuffer) flush(emit func(TextStreamPart)) {
	if b.text != "" || b.metadata != nil {
		emit(b.part(b.text))
		b.text, b.metadata = "", nil
	}
}

func (b *smoothBuffer) part(text string) TextStreamPart {
	if b.reasoning {
		return StreamReasoningDelta{ID: b.id, Text: text, ProviderMetadata: b.metadata}
	}
	return StreamTextDelta{ID: b.id, Text: text, ProviderMetadata: b.metadata}
}

func smoothStreamWordChunks(buffer string) (string, bool) {
	var word, space bool
	for i, r := range buffer {
		if ecmascript.IsSpace(r) {
			space = word
			continue
		}
		if space {
			return buffer[:i], true
		}
		word = true
	}
	return buffer, space
}

func waitSmoothStream(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
