package provider

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestToolResultContentValue_LegacyJSONBoundary(t *testing.T) {
	for _, kind := range []string{"file-data", "file-url", "file-reference", "file-id", "image-data", "image-url", "image-file-id", "image-file-reference"} {
		t.Run(kind, func(t *testing.T) {
			var value ToolResultContentValue
			err := json.Unmarshal([]byte(fmt.Sprintf(`{"type":%q,"data":"dGVzdA==","url":"https://example.com/a.png","fileId":"file-1","providerReference":{"mock":"file-1"},"mediaType":"image/png"}`, kind)), &value)
			assert.ErrorContains(t, err, "unsupported tool-result content type")
		})
	}
}
