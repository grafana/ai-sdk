package stackcatalog

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/grafana/grafana-app-sdk/resource"
)

const maxSecureValueBytes = 24 << 10

// ParseBedrockCredentials decodes one saved SigV4 bundle without probing AWS.
// Errors never contain details from the input.
func ParseBedrockCredentials(raw resource.RawSecureValue) (aws.Credentials, error) {
	if len(raw) > maxSecureValueBytes {
		return aws.Credentials{}, errors.New("exceeds the Grafana secure value size limit")
	}
	var bundle struct {
		AccessKeyID     string  `json:"accessKeyId"`
		SecretAccessKey string  `json:"secretAccessKey"`
		SessionToken    *string `json:"sessionToken"`
	}
	if !utf8.ValidString(string(raw)) || json.Unmarshal([]byte(raw), &bundle) != nil ||
		!validCredentialField(bundle.AccessKeyID) || !validCredentialField(bundle.SecretAccessKey) ||
		(bundle.SessionToken != nil && !validCredentialField(*bundle.SessionToken)) {
		return aws.Credentials{}, errors.New("must contain a Bedrock SigV4 credential bundle with accessKeyId and secretAccessKey and an optional sessionToken")
	}
	return aws.Credentials{AccessKeyID: bundle.AccessKeyID, SecretAccessKey: bundle.SecretAccessKey, SessionToken: deref(bundle.SessionToken)}, nil
}

func validCredentialField(value string) bool {
	if strings.TrimSpace(value) == "" {
		return false
	}
	for i := range len(value) {
		if value[i] < ' ' || value[i] == 0x7f {
			return false
		}
	}
	return true
}
