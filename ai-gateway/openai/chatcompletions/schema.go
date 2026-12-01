package chatcompletions

import (
	"bytes"
	"encoding/json"

	"github.com/grafana/ai-sdk/schema"
)

func compileSchema(raw json.RawMessage) (*schema.CompiledSchema, error) {
	if !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
		return nil, errRequest
	}
	compiled, err := schema.CompileSelfContainedSchema(raw)
	if err != nil {
		return nil, errRequest
	}
	return compiled, nil
}
