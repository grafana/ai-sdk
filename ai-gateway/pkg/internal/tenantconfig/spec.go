package tenantconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/grafana/grafana-app-sdk/resource"

	middlewarev1alpha1 "github.com/grafana/ai-sdk/ai-gateway/pkg/internal/middleware/v1alpha1"
)

const (
	specType    = "type"
	specEnabled = "enabled"
)

// errInvalidSpec reports a spec that is not a Middleware spec. It never
// describes the content, which may hold configuration values or keys.
var errInvalidSpec = errors.New("middleware: spec is not a valid Middleware spec")

// errInvalidObject refuses an object that can't be decoded, without
// describing it.
var errInvalidObject = apierrors.NewBadRequest("middleware: the object is not a valid Middleware")

// Spec is a decoded Middleware spec.
type Spec struct {
	Type    string
	Enabled bool
	// Members holds every spec field other than type and enabled, keyed by
	// name, each in canonical JSON: compact, with object keys sorted and no
	// HTML escaping. Equal configurations encode equally.
	Members map[string]json.RawMessage
}

// DecodeSpec decodes a Middleware spec without decoding its members into the
// generated Go types, so it sees members of any type. Errors never contain
// spec content.
func DecodeSpec(raw json.RawMessage) (Spec, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return Spec{}, errInvalidSpec
	}
	var spec Spec
	if json.Unmarshal(fields[specType], &spec.Type) != nil || spec.Type == "" {
		return Spec{}, errInvalidSpec
	}
	if json.Unmarshal(fields[specEnabled], &spec.Enabled) != nil {
		return Spec{}, errInvalidSpec
	}
	delete(fields, specType)
	delete(fields, specEnabled)
	for name, raw := range fields {
		member, err := canonical(raw)
		if err != nil {
			return Spec{}, errInvalidSpec
		}
		fields[name] = member
	}
	spec.Members = fields
	return spec, nil
}

func canonical(raw json.RawMessage) (json.RawMessage, error) {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(encoded.Bytes(), []byte("\n")), nil
}

// Middleware is the Middleware object admission reviews: the generated
// object's metadata and methods, with the spec kept as raw JSON. Its decoder
// never decodes the spec, so a spec that doesn't match the generated types
// can't produce an error that echoes its values.
type Middleware struct {
	middlewarev1alpha1.Middleware
	RawSpec json.RawMessage
}

type middlewareEnvelope struct {
	metav1.TypeMeta
	Metadata metav1.ObjectMeta `json:"metadata"`
	Spec     json.RawMessage   `json:"spec,omitempty"`
}

// UnmarshalJSON decodes the object's type and metadata and keeps its spec.
func (m *Middleware) UnmarshalJSON(data []byte) error {
	var envelope middlewareEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return errInvalidObject
	}
	m.Middleware = middlewarev1alpha1.Middleware{TypeMeta: envelope.TypeMeta, ObjectMeta: envelope.Metadata}
	m.RawSpec = envelope.Spec
	return nil
}

// MarshalJSON encodes the object with its raw spec.
func (m *Middleware) MarshalJSON() ([]byte, error) {
	return json.Marshal(middlewareEnvelope{TypeMeta: m.TypeMeta, Metadata: m.ObjectMeta, Spec: m.RawSpec})
}

// codec reads Middleware objects without decoding their specs. Its errors are
// fixed 400 refusals, so a malformed object never reaches the caller as
// decoder text that quotes it.
type codec struct{}

func (codec) Read(reader io.Reader, into resource.Object) error {
	data, err := io.ReadAll(reader)
	if err != nil || json.Unmarshal(data, into) != nil {
		return errInvalidObject
	}
	return nil
}

func (codec) Write(writer io.Writer, from resource.Object) error {
	return json.NewEncoder(writer).Encode(from)
}

// Copy returns a deep copy.
func (m *Middleware) Copy() resource.Object {
	return &Middleware{Middleware: *m.DeepCopy(), RawSpec: bytes.Clone(m.RawSpec)}
}

// DeepCopyObject returns a deep copy.
func (m *Middleware) DeepCopyObject() runtime.Object { return m.Copy() }

var kind = resource.Kind{
	Schema: resource.NewSimpleSchema(middlewarev1alpha1.Schema().Group(), middlewarev1alpha1.Schema().Version(), &Middleware{}, &middlewarev1alpha1.MiddlewareList{},
		resource.WithKind(middlewarev1alpha1.Schema().Kind()), resource.WithPlural(middlewarev1alpha1.Schema().Plural()), resource.WithScope(middlewarev1alpha1.Schema().Scope())),
	Codecs: map[resource.KindEncoding]resource.Codec{resource.KindEncodingJSON: codec{}},
}

// Kind returns the Middleware kind admission manages: the generated kind's
// schema with [Middleware] objects.
func Kind() resource.Kind { return kind }
