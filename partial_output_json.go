package aisdk

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
)

func canonicalPartialJSON(data json.RawMessage) (string, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return "", err
	}
	if len(bytes.Trim(data[decoder.InputOffset():], " \t\r\n")) != 0 {
		return "", fmt.Errorf("aisdk: trailing data after partial JSON value")
	}
	canonical, err := json.Marshal(normalizePartialJSONNumbers(value))
	return string(canonical), err
}

func normalizePartialJSONNumbers(value any) any {
	switch v := value.(type) {
	case json.Number:
		return normalizePartialJSONNumber(v)
	case []any:
		for i, item := range v {
			v[i] = normalizePartialJSONNumbers(item)
		}
	case map[string]any:
		for key, item := range v {
			v[key] = normalizePartialJSONNumbers(item)
		}
	}
	return value
}

func normalizePartialJSONNumber(number json.Number) json.Number {
	mantissa := string(number)
	var exponentText string
	if i := strings.IndexAny(mantissa, "eE"); i >= 0 {
		exponentText = mantissa[i+1:]
		mantissa = mantissa[:i]
	}

	unsigned, negative := strings.CutPrefix(mantissa, "-")
	integer, fraction, _ := strings.Cut(unsigned, ".")
	digits := strings.TrimLeft(integer+fraction, "0")
	if digits == "" {
		return "0"
	}
	coefficient := strings.TrimRight(digits, "0")
	var exponent big.Int
	if exponentText != "" {
		exponent.SetString(exponentText, 10)
	}
	exponent.Add(&exponent, big.NewInt(int64(len(digits)-len(coefficient)-len(fraction))))
	if negative {
		coefficient = "-" + coefficient
	}
	return json.Number(coefficient + "e" + exponent.String())
}
