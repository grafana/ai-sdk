# Structured output

Use structured output when application code needs validated data for extraction,
classification, routing, form completion, or a typed API response.

Structured output improves shape reliability, but it does not make model values
factually correct. Continue to validate business rules before acting on them.

## Choose an output shape

- `Object[T]` for one typed value
- `Array[T]` for repeated typed values
- `Choice` for one value from a fixed set
- `JSON` for schema-constrained JSON without a Go result type

Typed objects and arrays provide compile-time result shapes. `Choice` constrains
the result to one value from a fixed set.

## Define a schema from Go

```go
type AlertTriage struct {
	Severity  string `json:"severity" jsonschema:"enum=critical,enum=warning,enum=info"`
	RootCause string `json:"rootCause" jsonschema:"description=Likely root cause in one sentence"`
}

schemaValue, err := schema.SchemaFor[AlertTriage]()
if err != nil {
	return err
}

objectOutput, err := output.Object[AlertTriage](schemaValue)
if err != nil {
	return err
}
```

Use field descriptions to provide meaning the model cannot infer from the JSON
name. Keep schemas as small as the application contract allows. Dynamic callers
can use `SchemaFromJSON` or `SchemaFromFile`.

## Generate and validate a value

```go
result, err := output.GenerateObject[AlertTriage](ctx, model, objectOutput,
	aisdk.WithSystem("Triage the alert into the required structure."),
	aisdk.WithModelMessages(provider.UserText(alertText)),
)
if err != nil {
	return err
}

triage, err := result.Object()
if err != nil {
	return err
}
```

`Object()` returns the typed value only after JSON parsing and schema validation.
Handle both the generation error and the output-access error.

Run [`examples/structured-extraction`](../../examples/structured-extraction)
for a complete alert-triage workflow.

## Repair invalid model text

Pass `aisdk.WithRepairText` when invalid JSON or a schema mismatch can be
repaired locally. The callback receives the original model text and the parse
error. Return repaired text and `true` to validate it once more, `false` with
no error to keep the original failure, or an error to return that failure.

```go
result, err := output.GenerateObject[AlertTriage](ctx, model, objectOutput,
    aisdk.WithModelMessages(provider.UserText(alertText)),
    aisdk.WithRepairText(func(text string, parseErr error) (string, bool, error) {
        repaired, err := repairLocally(text, parseErr)
        return repaired, err == nil, err
    }),
)
```

The same option works with `StreamObject` and direct `GenerateText`/`StreamText`
calls using `WithOutput`. Repair does not call the model again or rewrite raw
text, UI chunks, partial results, response metadata, or usage. Schema-valid
text that fails Go typed conversion is not repairable by this option. The
callback runs synchronously at final parsing; keep it bounded. Handle output
errors through `Object()` or `OutputError` as usual.

## Stream structured output

Use `StreamObject` when the caller benefits from incremental progress. The final
`Object()` call blocks until a complete validated value is available:

```go
result := output.StreamObject[AlertTriage](ctx, model, objectOutput, opts...)

drained := make(chan struct{})
go func() {
	defer close(drained)
	for range result.FullStream() {
	}
}()

for partial := range result.PartialOutputStream() {
	publishProgress(partial)
}
<-drained

if err := result.Err(); err != nil {
	return err
}
triage, err := result.Object()
```

The full orchestration stream and partial-output stream are independent. Drain
the full stream concurrently whenever you consume partial output directly.
Partial JSON is incomplete by definition; use it for previews, not database
writes or irreversible actions.

For array output, use [`output.TypedElementStream`](https://pkg.go.dev/github.com/grafana/ai-sdk/output#TypedElementStream)
when a best-effort view is enough. With `output.Array[json.RawMessage]` and a
schema that allows both integers and strings, the raw stream and final array
preserve all of `[1, "bad", 3]`, but `output.TypedElementStream[int]` yields only
`1` and `3`. The helper's conversion failure does not set a result error.
If you need to handle each conversion failure, range over
`result.ElementStream()` instead and call `json.Unmarshal` yourself.
Do not read both views on the same result: the typed helper consumes the raw
channel, not a copy.

Drain `FullStream` concurrently with either element view. Canceling generation
stops the run, not a blocked send to the element consumer. Keep draining the
element channel until it closes; it may still have queued values. Handle
cancellation through the run context or the full stream's abort event, not
through `ElementStreamError`.

`output.WithMinItems` and `output.WithMaxItems` bound an array. They apply
only to `output.Array`, so passing them to another output does not compile. The
bounds are sent to the provider in the schema and checked on the final result.
If any step exceeds the maximum number of schema-valid elements, the element
stream stops accepting new elements, and `ElementStreamError` reports the
overflow without waiting for queued elements to be sent. The channel closes
after sending those elements. An element that the typed helper skips still
counts toward the maximum. The count carries over between steps, so a later
step's array only adds elements past those already delivered. Schema-invalid
items are omitted from the element stream. `OutputError` separately reports
final schema, bounds, or decode failures for the type chosen in `output.Array`,
not for the type chosen in `TypedElementStream`. A successful `WithRepairText`
repair can clear the final output error without changing the streamed elements
or overflow report.

## Stream JSON to `useObject`

`useObject` consumes the same plain text JSON stream written by
`WriteTextStream`:

```go
result := output.StreamObject[AlertTriage](r.Context(), model, objectOutput, opts...)
if err := aisdk.WriteTextStream(w, result.StreamTextResult); err != nil {
	return err
}
```

The frontend still supplies its schema to `useObject`; the Go output schema
constrains and validates provider output on the server.

## Provider support

Providers differ in native structured-output support. The SDK supplies the
requested response format and reports unsupported settings or provider-specific
limitations through errors or warnings. Consult the provider page when strict
schema behavior matters.

## Reference

- [`output` package](https://pkg.go.dev/github.com/grafana/ai-sdk/output)
- [`schema` package](https://pkg.go.dev/github.com/grafana/ai-sdk/schema)

---

← [Tool approval](tool-approval.md) · [Docs index](../README.md) · [Agent loops →](agent-loops.md)
