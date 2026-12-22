//go:build conformance

package conformance

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
)

type comparisonLog struct {
	errors []string
}

func (l *comparisonLog) Helper() {}
func (l *comparisonLog) Errorf(format string, args ...any) {
	l.errors = append(l.errors, fmt.Sprintf(format, args...))
}

// CompareScenario compares a scenario result with the fixture's direct
// expectations. The gateway lane additionally applies the
// registered Gateway projection equivalences in upstream.yaml.
func CompareScenario(tc TestCase, result ScenarioResult, requests []RequestSnapshot, gateway bool, operatorResponsesBodies []string) ([]string, error) {
	dir := tc.Dir
	cfg, err := LoadConfig(filepath.Join(dir, "config.yaml"))
	if err != nil {
		return nil, err
	}
	log := &comparisonLog{errors: []string{}}
	if cfg.ExpectStreamError {
		assert.NotEmpty(log, result.Error, "expected stream error")
	} else {
		assert.Empty(log, result.Error, "unexpected execution error")
	}
	if cfg.Operation == OperationGenerate {
		actual := result.Generate
		if gateway {
			actual, err = withoutUnaryGatewayOverview(actual)
			if err != nil {
				return nil, err
			}
		}
		if err := compareJSONArtifact(log, filepath.Join(dir, "expected-generate.json"), actual); err != nil {
			return nil, err
		}
	} else {
		expected, err := LoadExpected(filepath.Join(dir, "expected.jsonl"))
		if err != nil {
			return nil, err
		}
		CompareChunks(log, expected, result.Chunks)
		actualParts := result.ProviderParts
		if gateway {
			actualParts = withoutGatewayFinishOverview(actualParts)
		}
		if err := compareProviderParts(log, filepath.Join(dir, providerPartsFile), actualParts, providerPartsProviders[tc.Provider], gateway); err != nil {
			return nil, err
		}
	}
	expectedRequests, err := LoadExpectedRequests(filepath.Join(dir, "expected-requests.jsonl"))
	if err != nil {
		return nil, err
	}
	if operatorResponsesBodies != nil {
		if !gateway || (tc.Provider != "openai" && tc.Provider != "bedrock-mantle") {
			return nil, fmt.Errorf("operator Responses expectation requires a Gateway Responses row")
		}
		if err := applyOperatorResponsesExpectation(expectedRequests, operatorResponsesBodies); err != nil {
			return nil, err
		}
	}
	for i := range requests {
		body, err := json.Marshal(requests[i].Body)
		if err != nil {
			return nil, err
		}
		requests[i].provider = tc.Provider
		requests[i].Body, err = decodeJSONBody(body)
		if err != nil {
			return nil, err
		}
	}
	CompareRequestSnapshots(log, expectedRequests, requests)
	if cfg.ExpectOutputValidationError {
		if _, err := os.Stat(filepath.Join(dir, "expected-object.json")); !os.IsNotExist(err) {
			log.Errorf("expected-object.json must be absent for schema rejection")
		}
		assert.Nil(log, result.Object, "unexpected parsed structured output")
		assert.Equal(log, outputSchemaValidation, result.OutputFailure, "expected a schema-validation error")
	}
	if cfg.AssertOutputValue {
		assert.Empty(log, result.OutputFailure, "unexpected output failure")
		if _, _, err := loadExpectedOutputObject(filepath.Join(dir, "expected-object.json"), true); err != nil {
			log.Errorf("%v", err)
		}
	}
	for _, artifact := range []struct {
		name  string
		value any
	}{
		{"expected-usage.json", result.Usage},
		{"expected-object.json", result.Object},
	} {
		path := filepath.Join(dir, artifact.name)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return nil, err
		}
		value := artifact.value
		if artifact.name == "expected-object.json" && value == nil && !cfg.AssertOutputValue {
			var text strings.Builder
			for _, chunk := range result.Chunks {
				if chunk["type"] == "text-delta" {
					delta, _ := chunk["delta"].(string)
					text.WriteString(delta)
				}
			}
			if err := json.Unmarshal([]byte(text.String()), &value); err != nil {
				log.Errorf("reconstructing output object: %v", err)
			}
		}
		if err := compareJSONArtifact(log, path, value); err != nil {
			return nil, err
		}
	}
	return log.errors, nil
}

func applyOperatorResponsesExpectation(expected []RequestSnapshot, bodies []string) error {
	if len(expected) != len(bodies) {
		return fmt.Errorf("operator Responses reference captured %d requests, want %d", len(bodies), len(expected))
	}
	for i, request := range expected {
		body, ok := request.Body.(map[string]any)
		if !ok {
			return fmt.Errorf("operator Responses expected request %d is not an object", i)
		}
		reference, err := decodeJSONBody([]byte(bodies[i]))
		if err != nil {
			return fmt.Errorf("decoding operator Responses reference request %d: %w", i, err)
		}
		fields, ok := reference.(map[string]any)
		if !ok || fields["store"] != false {
			return fmt.Errorf("operator Responses reference request %d must set store to false", i)
		}
		input, ok := fields["input"].([]any)
		if !ok {
			return fmt.Errorf("operator Responses reference request %d must have an input array", i)
		}
		referenceInclude, ok := fields["include"].([]any)
		if !ok && fields["include"] != nil {
			return fmt.Errorf("operator Responses reference request %d must have an include array of strings", i)
		}
		for _, value := range referenceInclude {
			if _, ok := value.(string); !ok {
				return fmt.Errorf("operator Responses reference request %d must have an include array of strings", i)
			}
		}
		body["store"] = false
		body["input"] = input
		const encrypted = "reasoning.encrypted_content"
		include, _ := body["include"].([]any)
		if slices.Contains(referenceInclude, any(encrypted)) && !slices.Contains(include, any(encrypted)) {
			body["include"] = append([]any{encrypted}, include...)
		}
	}
	return nil
}

func withoutUnaryGatewayOverview(result any) (any, error) {
	encoded, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("encoding unary capture: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(encoded))
	dec.UseNumber()
	var decoded any
	if err := dec.Decode(&decoded); err != nil {
		return nil, fmt.Errorf("decoding unary capture: %w", err)
	}
	if object, ok := decoded.(map[string]any); ok {
		return withoutGatewayOverview(object), nil
	}
	return decoded, nil
}

func withoutGatewayFinishOverview(calls []providerPartsCall) []providerPartsCall {
	normalized := make([]providerPartsCall, len(calls))
	for i, call := range calls {
		normalized[i] = make(providerPartsCall, len(call))
		for j, part := range call {
			if part["type"] == string(provider.PartFinish) {
				part = withoutGatewayOverview(part)
			}
			normalized[i][j] = part
		}
	}
	return normalized
}

func withoutGatewayOverview(result map[string]any) map[string]any {
	metadata, _ := result["providerMetadata"].(map[string]any)
	gateway, _ := metadata["gateway"].(map[string]any)
	if _, ok := gateway["execution"]; !ok {
		return result
	}
	rest := maps.Clone(gateway)
	delete(rest, "execution")
	delete(rest, "routing")
	metadata = maps.Clone(metadata)
	if len(rest) == 0 {
		delete(metadata, "gateway")
	} else {
		metadata["gateway"] = rest
	}
	result = maps.Clone(result)
	if len(metadata) == 0 {
		delete(result, "providerMetadata")
	} else {
		result["providerMetadata"] = metadata
	}
	return result
}

func compareProviderParts(log *comparisonLog, path string, actual []providerPartsCall, required, gateway bool) error {
	expected, err := loadExpectedProviderParts(path)
	if !required && os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if mismatch := providerPartsMismatchInLane(expected, actual, gateway); mismatch != "" {
		log.Errorf("provider parts differ from upstream: %s", mismatch)
	}
	return nil
}

func compareJSONArtifact(log *comparisonLog, path string, value any) error {
	expected, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	actual, err := json.Marshal(value)
	if err != nil {
		return err
	}
	assert.JSONEq(log, string(expected), string(actual), filepath.Base(path))
	return nil
}
