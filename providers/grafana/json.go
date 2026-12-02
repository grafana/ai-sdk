package grafana

import (
	"encoding/json"
	"unicode/utf8"
)

const maxSafeInteger = 1<<53 - 1

func validJSON(data []byte) bool { return utf8.Valid(data) && json.Valid(data) }

func validSafeCounts(values ...*int) bool {
	for _, value := range values {
		if value != nil && (*value < 0 || int64(*value) > maxSafeInteger) {
			return false
		}
	}
	return true
}

func decodeType[T ~string](data []byte) (T, error) {
	var discriminator struct {
		Type *T `json:"type"`
	}
	err := json.Unmarshal(data, &discriminator)
	if discriminator.Type == nil {
		return "", err
	}
	return *discriminator.Type, err
}

type optionalNonNull[T any] struct {
	value   *T
	present bool
}

func (o *optionalNonNull[T]) UnmarshalJSON(data []byte) error {
	o.present = true
	return json.Unmarshal(data, &o.value)
}

func (o optionalNonNull[T]) valid() bool { return !o.present || o.value != nil }

func nonempty(value *string) bool { return value != nil && *value != "" }

func enabled(value *bool) bool { return value != nil && *value }
