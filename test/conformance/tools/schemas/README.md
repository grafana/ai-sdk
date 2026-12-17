# Published Chat Completions schemas

`openai-chat.json` contains the components needed by the Chat Completions
request, JSON completion, SSE chunk and JSON error schemas in [OpenAI OpenAPI 3.1 at
`abe304d1e5f1264fd3a11499ab57c0d17f5c1df3`](https://github.com/openai/openai-openapi/blob/abe304d1e5f1264fd3a11499ab57c0d17f5c1df3/openapi.json).
This was the most recent published snapshot before the pinned OpenAI Node SDK
7.65.0 release, not a claim that it matches the SDK's internal schema exactly.
The existing pinned Ajv validates the schemas offline. See [OpenAI's MIT license](OPENAI-LICENSE).

To extract the same component closure (only description annotations are removed),
run from this directory:

```bash
spec=$(mktemp)
curl -fsSL https://raw.githubusercontent.com/openai/openai-openapi/abe304d1e5f1264fd3a11499ab57c0d17f5c1df3/openapi.json -o "$spec"
python3 - "$spec" > openai-chat.json <<'PY'
import json, re, sys

with open(sys.argv[1]) as source:
    schemas = json.load(source)["components"]["schemas"]
selected = {}

def select(name):
    if name in selected:
        return
    selected[name] = schemas[name]
    for ref in re.findall(r'"\$ref": "#/components/schemas/([^"]+)"', json.dumps(schemas[name])):
        select(ref)

def strip(value):
    if isinstance(value, list):
        return [strip(item) for item in value]
    if isinstance(value, dict):
        return {key: strip(item) for key, item in value.items()
                if key != "description" or not isinstance(item, str)}
    return value

for name in ("CreateChatCompletionRequest", "CreateChatCompletionResponse", "CreateChatCompletionStreamResponse", "ErrorResponse"):
    select(name)
print('{\n  "components": {\n    "schemas": {')
print(",\n".join(f"      {json.dumps(key)}: {json.dumps(strip(value), separators=(',', ':'))}"
                for key, value in sorted(selected.items())))
print('    }\n  }\n}')
PY
rm "$spec"
```
