package aisdk

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

type canonicalUndefined struct{}

// ToolDrift describes differences between two tool fingerprint maps.
type ToolDrift struct {
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
	Changed []string `json:"changed"`
}

// FingerprintTools returns a stable digest for each tool's security-relevant
// definition fields: string description, input JSON schema, and title.
// It returns an error if serialization would change an exact schema number.
func FingerprintTools(tools ToolSet) (map[string]string, error) {
	fingerprints := make(map[string]string, len(tools))
	for name, tool := range tools {
		digest, err := fingerprintTool(tool)
		if err != nil {
			return nil, fmt.Errorf("aisdk: fingerprinting tool %q: %w", name, err)
		}
		fingerprints[name] = digest
	}
	return fingerprints, nil
}

// DetectToolDrift compares current tool fingerprints with a trusted baseline.
func DetectToolDrift(current, baseline map[string]string) ToolDrift {
	drift := ToolDrift{
		Added:   []string{},
		Removed: []string{},
		Changed: []string{},
	}

	currentNames := make([]string, 0, len(current))
	for name := range current {
		currentNames = append(currentNames, name)
	}
	sort.Strings(currentNames)

	for _, name := range currentNames {
		baselineDigest, ok := baseline[name]
		if !ok {
			drift.Added = append(drift.Added, name)
			continue
		}
		if current[name] != baselineDigest {
			drift.Changed = append(drift.Changed, name)
		}
	}

	baselineNames := make([]string, 0, len(baseline))
	for name := range baseline {
		baselineNames = append(baselineNames, name)
	}
	sort.Strings(baselineNames)

	for _, name := range baselineNames {
		if _, ok := current[name]; !ok {
			drift.Removed = append(drift.Removed, name)
		}
	}

	return drift
}

func fingerprintTool(tool Tool) (string, error) {
	data, err := fingerprintCanonicalJSON(tool)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return base64.RawURLEncoding.EncodeToString(digest[:]), nil
}

func fingerprintCanonicalJSON(tool Tool) ([]byte, error) {
	inputSchema, err := toolFingerprintSchema(tool)
	if err != nil {
		return nil, err
	}

	title := any(canonicalUndefined{})
	if tool.Title != "" {
		title = tool.Title
	}

	payload := map[string]any{
		"description": tagToolDescription(tool.Description),
		"inputSchema": inputSchema,
		"title":       title,
	}
	return appendFingerprintJSON(nil, payload)
}

func tagToolDescription(description string) map[string]any {
	if description == "" {
		return map[string]any{"type": "none"}
	}
	return map[string]any{"type": "string", "value": description}
}

func toolFingerprintSchema(tool Tool) (any, error) {
	raw := tool.InputSchema.JSON()
	if len(raw) == 0 {
		return map[string]any{
			"type":                 "object",
			"properties":           map[string]any{},
			"additionalProperties": false,
		}, nil
	}
	decoder := jsontext.NewDecoder(bytes.NewBuffer(raw), jsontext.AllowDuplicateNames(true))
	for {
		token, err := decoder.ReadToken()
		if err == io.EOF {
			return decodeCanonicalJSON(raw)
		}
		if err != nil {
			return nil, fmt.Errorf("tool fingerprint schema is not valid Unicode JSON: %w", err)
		}
		if token.Kind() == '0' {
			var scratch [32]byte
			if _, err := appendFingerprintNumber(scratch[:0], json.Number(token.String())); err != nil {
				return nil, err
			}
		}
	}
}

func appendFingerprintJSON(dst []byte, value any) ([]byte, error) {
	switch v := value.(type) {
	case nil:
		return append(dst, "null"...), nil
	case canonicalUndefined:
		return append(dst, "undefined"...), nil
	case bool:
		return strconv.AppendBool(dst, v), nil
	case string:
		return jsontext.AppendQuote(dst, v)
	case json.Number:
		return appendFingerprintNumber(dst, v)
	case []any:
		dst = append(dst, '[')
		for i, item := range v {
			if i > 0 {
				dst = append(dst, ',')
			}
			var err error
			dst, err = appendFingerprintJSON(dst, item)
			if err != nil {
				return nil, err
			}
		}
		return append(dst, ']'), nil
	case map[string]any:
		type objectKey struct {
			name  string
			units []uint16
		}
		keys := make([]objectKey, 0, len(v))
		for name := range v {
			keys = append(keys, objectKey{name, utf16.Encode([]rune(name))})
		}
		slices.SortFunc(keys, func(a, b objectKey) int { return slices.Compare(a.units, b.units) })
		dst = append(dst, '{')
		for i, key := range keys {
			if i > 0 {
				dst = append(dst, ',')
			}
			var err error
			dst, err = jsontext.AppendQuote(dst, key.name)
			if err != nil {
				return nil, err
			}
			dst, err = appendFingerprintJSON(append(dst, ':'), v[key.name])
			if err != nil {
				return nil, err
			}
		}
		return append(dst, '}'), nil
	default:
		return nil, fmt.Errorf("unsupported tool fingerprint value %T", value)
	}
}

func appendFingerprintNumber(dst []byte, n json.Number) ([]byte, error) {
	digits, exponent, ok := fingerprintDecimal(n.String())
	if digits == "" && ok {
		return append(dst, '0'), nil
	}
	if ok {
		f, err := strconv.ParseFloat(digits+"e"+strconv.Itoa(exponent), 64)
		if err == nil {
			start := len(dst)
			dst = jsontext.AppendFloat(dst, f, 64)
			formatted := string(dst[start:])
			if n.String() == formatted {
				return dst, nil
			}
			wantDigits, wantExponent, valid := fingerprintDecimal(formatted)
			if valid && digits == wantDigits && exponent == wantExponent {
				return dst, nil
			}
		}
	}
	return nil, fmt.Errorf("schema number %q cannot be serialized without losing precision", n)
}

func fingerprintDecimal(number string) (digits string, exponent int, ok bool) {
	rawExponent := "0"
	if i := strings.IndexAny(number, "eE"); i != -1 {
		number, rawExponent = number[:i], number[i+1:]
	}
	negative := strings.HasPrefix(number, "-")
	whole, fraction, _ := strings.Cut(strings.TrimPrefix(number, "-"), ".")
	coefficient := strings.TrimLeft(whole+fraction, "0")
	digits = strings.TrimRight(coefficient, "0")
	if digits == "" {
		return "", 0, true
	}
	const maxFloat64Digits = 17
	const minDecimalExponent, maxDecimalExponent = -324, 308
	shift := len(coefficient) - len(digits) - len(fraction)
	e, err := strconv.Atoi(rawExponent)
	if err != nil || len(digits) > maxFloat64Digits ||
		e < minDecimalExponent-shift || e > maxDecimalExponent-shift {
		return "", 0, false
	}
	if negative {
		digits = "-" + digits
	}
	return digits, e + shift, true
}

func canonicalJSONString(value any) (string, error) {
	decoded, err := normalizeCanonicalValue(value)
	if err != nil {
		return "", err
	}
	return writeCanonicalJSON(decoded)
}

func normalizeCanonicalValue(value any) (any, error) {
	switch v := value.(type) {
	case canonicalUndefined:
		return v, nil
	case json.RawMessage:
		return decodeCanonicalJSON(v)
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			normalized, err := normalizeCanonicalValue(item)
			if err != nil {
				return nil, err
			}
			out[key] = normalized
		}
		return out, nil
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			normalized, err := normalizeCanonicalValue(item)
			if err != nil {
				return nil, err
			}
			out[i] = normalized
		}
		return out, nil
	default:
		data, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		return decodeCanonicalJSON(data)
	}
}

func decodeCanonicalJSON(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	return value, nil
}

func writeCanonicalJSON(value any) (string, error) {
	switch v := value.(type) {
	case nil:
		return "null", nil
	case canonicalUndefined:
		return "undefined", nil
	case bool:
		if v {
			return "true", nil
		}
		return "false", nil
	case string:
		return strconv.Quote(v), nil
	case json.Number:
		return v.String(), nil
	case float64:
		data, err := json.Marshal(v)
		return string(data), err
	case []any:
		parts := make([]string, len(v))
		for i, item := range v {
			part, err := writeCanonicalJSON(item)
			if err != nil {
				return "", err
			}
			parts[i] = part
		}
		return "[" + strings.Join(parts, ",") + "]", nil
	case map[string]any:
		keys := make([]string, 0, len(v))
		for key := range v {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		entries := make([]string, len(keys))
		for i, key := range keys {
			part, err := writeCanonicalJSON(v[key])
			if err != nil {
				return "", err
			}
			entries[i] = strconv.Quote(key) + ":" + part
		}
		return "{" + strings.Join(entries, ",") + "}", nil
	default:
		return "", fmt.Errorf("unsupported canonical JSON value %T", value)
	}
}
