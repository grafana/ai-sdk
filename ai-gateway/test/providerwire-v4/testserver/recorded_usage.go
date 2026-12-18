package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/provider"
	anthropicprovider "github.com/grafana/ai-sdk/providers/anthropic"
	bedrockprovider "github.com/grafana/ai-sdk/providers/bedrock"
	openaiprovider "github.com/grafana/ai-sdk/providers/openai"
	openaisdk "github.com/openai/openai-go/v4"
	openaioption "github.com/openai/openai-go/v4/option"
	"go.yaml.in/yaml/v4"
)

const (
	conformanceDefaultPrompt = "test"
	familyAnthropic          = "anthropic"
	familyBedrock            = "bedrock"
	bedrockEventStreamType   = "application/vnd.amazon.eventstream"
)

type recordedUsageEvent struct {
	line []byte
	kind string
}
type recordedNativeRequest struct {
	Method  string      `json:"method"`
	URL     string      `json:"url"`
	Headers http.Header `json:"headers"`
	Body    string      `json:"body"`
}

func registerRecordedUsage(mux *http.ServeMux, root string) (func(), error) {
	var entries []catalog.StaticEntry
	var servers []*httptest.Server
	closeServers := func() {
		for _, server := range servers {
			server.Close()
		}
	}
	fixtures := []struct{ name, dir, family string }{
		{"usage-compaction-advisor", filepath.Join(root, "usage-compaction-advisor"), familyAnthropic},
		{"usage-fallback", filepath.Join(root, "usage-fallback"), familyAnthropic},
		{"simple-text", filepath.Join(root, "simple-text"), familyAnthropic},
		{"tool-call", filepath.Join(root, "tool-call"), familyAnthropic},
		{"thinking-tool-signature-roundtrip", filepath.Join(root, "thinking-tool-signature-roundtrip"), familyAnthropic},
		{"openai-reasoning-text", filepath.Join(root, "..", "..", "openai", "recorded", "reasoning-text"), "openai"},
		{"anthropic-programmatic-tool-calling", filepath.Join(root, "..", "upstream", "programmatic-tool-calling"), familyAnthropic},
		{"anthropic-tool-search-bm25", filepath.Join(root, "..", "upstream", "tool-search-bm25"), familyAnthropic},
		{"anthropic-tool-search-regex", filepath.Join(root, "..", "upstream", "tool-search-regex"), familyAnthropic},
		{"anthropic-tool-search-deferred-bm25", filepath.Join(root, "..", "upstream", "tool-search-deferred-bm25"), familyAnthropic},
		{"anthropic-tool-search-deferred-regex", filepath.Join(root, "..", "upstream", "tool-search-deferred-regex"), familyAnthropic},
		{"openai-reasoning-encrypted-content", filepath.Join(root, "..", "..", "openai", "upstream", "reasoning-encrypted-content"), "openai"},
		{"openai-shell", filepath.Join(root, "..", "..", "openai", "upstream", "shell"), "openai"},
		{"bedrock-json-tool-with-preamble", filepath.Join(root, "..", "..", "bedrock", "upstream", "json-tool-with-preamble"), familyBedrock},
		{"bedrock-json-tool-with-multiple-preamble-blocks", filepath.Join(root, "..", "..", "bedrock", "upstream", "json-tool-with-multiple-preamble-blocks"), familyBedrock},
		{"bedrock-json-with-tool", filepath.Join(root, "..", "..", "bedrock", "upstream", "json-with-tool"), familyBedrock},
		{"bedrock-json-with-tools", filepath.Join(root, "..", "..", "bedrock", "upstream", "json-with-tools"), familyBedrock},
	}
	for _, fixture := range fixtures {
		configBytes, err := os.ReadFile(filepath.Join(fixture.dir, "config.yaml"))
		if err != nil {
			closeServers()
			return nil, fmt.Errorf("reading recorded config: %w", err)
		}
		var config struct {
			Model  string `yaml:"model"`
			Prompt string `yaml:"prompt"`
		}
		if err := yaml.Unmarshal(configBytes, &config); err != nil || config.Model == "" {
			closeServers()
			return nil, fmt.Errorf("invalid recorded config for %s", fixture.name)
		}
		if config.Prompt == "" {
			config.Prompt = conformanceDefaultPrompt
		}
		paths, err := filepath.Glob(filepath.Join(fixture.dir, "input*.chunks.txt"))
		if err != nil || len(paths) == 0 {
			closeServers()
			return nil, fmt.Errorf("finding recorded input for %s", fixture.name)
		}
		streams := make([][]recordedUsageEvent, 0, len(paths))
		for _, path := range paths {
			input, err := os.ReadFile(path)
			if err != nil {
				closeServers()
				return nil, fmt.Errorf("reading recorded input: %w", err)
			}
			var events []recordedUsageEvent
			scanner := bufio.NewScanner(bytes.NewReader(input))
			scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
			for scanner.Scan() {
				line := scanner.Bytes()
				if len(line) == 0 {
					continue
				}
				kind, err := recordedEventKind(fixture.family, line)
				if err != nil {
					closeServers()
					return nil, fmt.Errorf("invalid recorded event for %s: %w", fixture.name, err)
				}
				events = append(events, recordedUsageEvent{line: bytes.Clone(line), kind: kind})
			}
			if err := scanner.Err(); err != nil || len(events) == 0 {
				closeServers()
				return nil, fmt.Errorf("scanning recorded input for %s", fixture.name)
			}
			streams = append(streams, events)
		}
		var mu sync.Mutex
		var requests []recordedNativeRequest
		start := httptest.NewServer
		if fixture.family != familyAnthropic && fixture.family != familyBedrock {
			start = httptest.NewTLSServer
		}
		backend := start(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(io.LimitReader(r.Body, (4<<20)+1))
			if err != nil || len(body) > 4<<20 {
				http.Error(w, "invalid native request", http.StatusBadRequest)
				return
			}
			mu.Lock()
			events := streams[len(requests)%len(streams)]
			requests = append(requests, recordedNativeRequest{Method: r.Method, URL: r.URL.RequestURI(), Headers: r.Header.Clone(), Body: string(body)})
			mu.Unlock()
			w.Header().Set("Cache-Control", "no-cache")
			if fixture.family == familyBedrock {
				w.Header().Set("Content-Type", bedrockEventStreamType)
				w.Header()["Date"] = nil
			} else {
				w.Header().Set("Content-Type", "text/event-stream")
			}
			w.WriteHeader(http.StatusOK)
			for _, event := range events {
				if err := writeRecordedEvent(w, fixture.family, event); err != nil {
					return
				}
				w.(http.Flusher).Flush()
			}
		}))
		servers = append(servers, backend)
		var model provider.LanguageModel
		switch fixture.family {
		case familyAnthropic:
			model = anthropicprovider.New("test-api-key", config.Model, anthropicprovider.WithRequestOptions(option.WithBaseURL(backend.URL), option.WithMaxRetries(0)))
		case familyBedrock:
			model = bedrockprovider.New(config.Model,
				bedrockprovider.WithBaseURL(backend.URL),
				bedrockprovider.WithRegion("us-east-1"),
				bedrockprovider.WithCredentials(credentials.NewStaticCredentialsProvider("AKID-test", "secret-test", "")),
			)
		default:
			model = openaiprovider.NewResponsesWithClient(openaisdk.NewClient(openaioption.WithAPIKey("test-api-key"), openaioption.WithBaseURL(backend.URL+"/v1"), openaioption.WithHTTPClient(backend.Client()), openaioption.WithMaxRetries(0)), config.Model)
		}
		entries = append(entries, catalog.StaticEntry{Info: catalog.ModelInfo{ID: fixture.name}, Model: model})
		mux.HandleFunc("GET /recorded-usage/"+fixture.name+"/requests", func(w http.ResponseWriter, _ *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"count": len(requests), "requests": requests})
		})
	}
	resolver, err := catalog.NewStatic(entries)
	if err != nil {
		closeServers()
		return nil, err
	}
	created, err := newWireHandler(execution.Config{Selector: execution.CatalogSelector(resolver), Limits: execution.Limits{
		StreamIdleDuration: 2 * time.Second, StreamDrainDuration: 100 * time.Millisecond,
	}})
	if err != nil {
		closeServers()
		return nil, err
	}
	mux.Handle("/recorded-usage/language-model", http.StripPrefix("/recorded-usage", created))
	return closeServers, nil
}

func recordedEventKind(family string, line []byte) (string, error) {
	if family == familyBedrock {
		var event map[string]json.RawMessage
		if err := json.Unmarshal(line, &event); err != nil || len(event) != 1 {
			return "", fmt.Errorf("expected one Bedrock event type")
		}
		for kind := range event {
			return kind, nil
		}
	}
	var event struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(line, &event) != nil || event.Type == "" {
		return "", fmt.Errorf("expected a typed event")
	}
	return event.Type, nil
}

func writeRecordedEvent(w io.Writer, family string, event recordedUsageEvent) error {
	if family != familyBedrock {
		_, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event.kind, event.line)
		return err
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(event.line, &payload); err != nil {
		return err
	}
	_, err := w.Write(bedrockEventStreamFrame(event.kind, payload[event.kind]))
	return err
}

func bedrockEventStreamFrame(eventType string, payload []byte) []byte {
	const stringHeaderType = 7
	var headers bytes.Buffer
	for _, header := range [][2]string{{":message-type", "event"}, {":event-type", eventType}, {":content-type", "application/json"}} {
		headers.WriteByte(byte(len(header[0])))
		headers.WriteString(header[0])
		headers.WriteByte(stringHeaderType)
		_ = binary.Write(&headers, binary.BigEndian, uint16(len(header[1])))
		headers.WriteString(header[1])
	}
	const preludeLength, checksumLength = 12, 4
	frame := make([]byte, 0, preludeLength+headers.Len()+len(payload)+checksumLength)
	frame = binary.BigEndian.AppendUint32(frame, uint32(preludeLength+headers.Len()+len(payload)+checksumLength))
	frame = binary.BigEndian.AppendUint32(frame, uint32(headers.Len()))
	frame = binary.BigEndian.AppendUint32(frame, crc32.ChecksumIEEE(frame))
	frame = append(frame, headers.Bytes()...)
	frame = append(frame, payload...)
	return binary.BigEndian.AppendUint32(frame, crc32.ChecksumIEEE(frame))
}
