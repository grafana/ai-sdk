package anthropic

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/anthropics/anthropic-sdk-go/v2/packages/param"
	vertexsdk "github.com/anthropics/anthropic-sdk-go/v2/vertex"
	"github.com/grafana/ai-sdk/internal/streamrecover"
	"github.com/grafana/ai-sdk/provider"
	"golang.org/x/oauth2/google"
)

const specVersion = "v4"

const (
	anthropicAPIVersion      = "2023-06-01"
	vertexAPIVersion         = "vertex-2023-10-16"
	vertexCloudPlatformScope = "https://www.googleapis.com/auth/cloud-platform"
	vertexMinRSAKeyBits      = 1024
)

var (
	vertexGoogleAuth             = vertexsdk.WithGoogleAuth
	vertexFindDefaultCredentials = google.FindDefaultCredentials
)

var vertexLocationPattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

type model struct {
	client        anthropic.Client
	modelID       string
	providerName  string
	isVertex      bool
	resolveModel  func(string) string
	requestOpts   []option.RequestOption
	authTokenFunc func(context.Context) (string, error)
	generateID    func() string
	capabilities  providerCapabilities
	httpClient    *http.Client
}

// New creates a LanguageModel for the direct Anthropic API.
func New(apiKey, modelID string, opts ...Option) provider.LanguageModel {
	return newDirectModel(modelID, option.WithHeader("X-Api-Key", apiKey), opts...)
}

func newDirectModel(modelID string, auth option.RequestOption, opts ...Option) *model {
	m := &model{
		requestOpts:  []option.RequestOption{option.WithQueryDel("beta")},
		modelID:      modelID,
		providerName: "anthropic",
		resolveModel: func(id string) string { return id },
		generateID:   defaultGenerateID,
		capabilities: directProviderCapabilities,
	}
	for _, o := range opts {
		o(m)
	}
	m.client = anthropic.NewClient(m.clientOptions(
		option.WithoutEnvironmentDefaults(),
		auth,
		option.WithHeader("anthropic-version", anthropicAPIVersion),
	)...)
	return m
}

// NewVertex creates a LanguageModel for Anthropic models on Google Vertex AI.
// location must be a single DNS label, such as "us-east5" or "global".
// Model IDs follow [ResolveVertexModelID].
//
// The underlying anthropic-sdk-go Vertex helper panics when the region is
// empty, when Application Default Credentials cannot be loaded, or when the
// authenticated HTTP client cannot be created. Those panics are recovered and
// returned as ordinary errors so callers can handle authentication failures
// without crashing the process. Use ctx for the model lifetime. With
// WithHTTPClient, model calls can cancel their wait for a shared token
// exchange without canceling that exchange. The default client retains the
// underlying SDK's synchronous token lookup.
func NewVertex(ctx context.Context, location, projectID, modelID string, opts ...Option) (provider.LanguageModel, error) {
	if err := checkVertexLocation(location); err != nil {
		return nil, err
	}
	m := newVertexModel(modelID, opts)
	if m.httpClient == nil {
		authOpt, err := vertexAuth(m.oauthContext(ctx, nil), location, projectID)
		if err != nil {
			return nil, err
		}
		m.client = anthropic.NewClient(authOpt)
		return m, nil
	}
	if location == "" {
		return nil, errors.New("anthropic vertex auth: region must be provided")
	}
	wait := newVertexCredentialWait(ctx)
	credCtx := m.oauthContext(ctx, wait)
	creds, err := discoverVertexCredentials(credCtx)
	if err != nil {
		return nil, fmt.Errorf("anthropic vertex auth: failed to find default credentials: %w", err)
	}
	if err := m.configureVertexClient(credCtx, location, projectID, creds, wait, os.Getenv("GOOGLE_CLOUD_QUOTA_PROJECT")); err != nil {
		return nil, err
	}
	return m, nil
}

// NewVertexWithCredentials creates a LanguageModel for Anthropic models on
// Google Vertex AI using only the supplied service account key, not Application
// Default Credentials or the ambient GOOGLE_CLOUD_QUOTA_PROJECT. It requires a
// location (one DNS label), project ID, and a "service_account" JSON key with
// client_email and a PKCS #1 or PKCS #8 RSA private_key of at least 1024 bits.
// Model IDs follow [ResolveVertexModelID].
//
// An omitted token_uri uses Google's default endpoint. If supplied, token_uri
// must be a string containing an absolute HTTPS URL without user info or a fragment. Use only
// trusted key documents: callers handling tenant input must construct the key
// document themselves with a fixed Google token endpoint.
//
// Construction validates key material locally. Token requests are lazy and
// honor ctx, which must remain valid for the lifetime of the model. Canceling
// a model call ends its wait without canceling a shared exchange.
func NewVertexWithCredentials(ctx context.Context, location, projectID, modelID string, serviceAccountKey []byte, opts ...Option) (provider.LanguageModel, error) {
	if location == "" || strings.TrimSpace(projectID) == "" {
		return nil, errors.New("anthropic vertex: location and project ID are required")
	}
	if err := checkVertexLocation(location); err != nil {
		return nil, err
	}
	if err := validateVertexTokenURI(serviceAccountKey); err != nil {
		return nil, err
	}
	jwtConfig, err := google.JWTConfigFromJSON(serviceAccountKey, vertexCloudPlatformScope)
	if err != nil {
		return nil, errors.New("anthropic vertex credentials: expected a service_account JSON key")
	}
	if strings.TrimSpace(jwtConfig.Email) == "" {
		return nil, errors.New("anthropic vertex credentials: client_email is required")
	}
	if !validPrivateKey(jwtConfig.PrivateKey) {
		return nil, fmt.Errorf("anthropic vertex credentials: private_key must be a PKCS #1 or PKCS #8 RSA key of at least %d bits", vertexMinRSAKeyBits)
	}
	m := newVertexModel(modelID, opts)
	if m.httpClient == nil {
		m.httpClient = &http.Client{}
	}
	wait := newVertexCredentialWait(ctx)
	credCtx := m.oauthContext(ctx, wait)
	creds := &google.Credentials{TokenSource: jwtConfig.TokenSource(credCtx)}
	if err := m.configureVertexClient(credCtx, location, projectID, creds, wait, ""); err != nil {
		return nil, err
	}
	return m, nil
}

func discoverVertexCredentials(ctx context.Context) (creds *google.Credentials, err error) {
	defer streamrecover.Recover(func() { err = errors.New("credential discovery panicked") })
	return vertexFindDefaultCredentials(ctx, vertexCloudPlatformScope)
}

func (m *model) configureVertexClient(ctx context.Context, location, projectID string, creds *google.Credentials, wait *vertexCredentialWait, quotaProject string) error {
	authOpt, err := recoverVertexAuth(func() option.RequestOption {
		return vertexsdk.WithCredentials(ctx, location, projectID, creds)
	})
	if err != nil {
		return err
	}
	wait.source = creds.TokenSource
	client := *m.httpClient
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	client.Transport = vertexModelTransport{base: base, wait: wait}
	clientOpts := []option.RequestOption{authOpt, option.WithHTTPClient(&client)}
	if quotaProject != "" {
		clientOpts = append(clientOpts, option.WithMiddleware(func(r *http.Request, next option.MiddlewareNext) (*http.Response, error) {
			r = r.Clone(r.Context())
			r.Header.Set("X-Goog-User-Project", quotaProject)
			return next(r)
		}))
	}
	m.client = anthropic.NewClient(clientOpts...)
	return nil
}

func validateVertexTokenURI(key []byte) error {
	var fields struct {
		TokenURI json.RawMessage `json:"token_uri"`
	}
	if err := json.Unmarshal(key, &fields); err != nil {
		return errors.New("anthropic vertex credentials: expected a service_account JSON key")
	}
	if len(fields.TokenURI) == 0 {
		return nil
	}
	var tokenURI string
	if json.Unmarshal(fields.TokenURI, &tokenURI) == nil {
		endpoint, err := url.Parse(tokenURI)
		if err == nil && endpoint.Scheme == "https" && endpoint.Hostname() != "" && endpoint.User == nil && endpoint.Fragment == "" {
			return nil
		}
	}
	return errors.New("anthropic vertex credentials: token_uri must be an absolute HTTPS URL without user info or a fragment")
}

// validPrivateKey accepts the key encodings oauth2 signs with.
func validPrivateKey(key []byte) bool {
	if block, _ := pem.Decode(key); block != nil {
		key = block.Bytes
	}
	if parsed, err := x509.ParsePKCS8PrivateKey(key); err == nil {
		rsaKey, ok := parsed.(*rsa.PrivateKey)
		return ok && rsaKey.N.BitLen() >= vertexMinRSAKeyBits
	}
	rsaKey, err := x509.ParsePKCS1PrivateKey(key)
	return err == nil && rsaKey.N.BitLen() >= vertexMinRSAKeyBits
}

// checkVertexLocation rejects a location that is not a single DNS label, since
// the location becomes part of the request host.
func checkVertexLocation(location string) error {
	if location != "" && !vertexLocationPattern.MatchString(location) {
		return errors.New("anthropic vertex: location must be a single DNS label of letters, digits and hyphens")
	}
	return nil
}

func newVertexModel(modelID string, opts []Option) *model {
	m := &model{
		requestOpts: []option.RequestOption{
			option.WithJSONSet("anthropic_version", vertexAPIVersion),
			option.WithQueryDel("beta"),
		},
		modelID:      modelID,
		providerName: "anthropic.vertex",
		isVertex:     true,
		resolveModel: ResolveVertexModelID,
		generateID:   defaultGenerateID,
		capabilities: vertexProviderCapabilities,
	}
	for _, o := range opts {
		o(m)
	}
	return m
}

// clientOptions prepends the configured HTTP client, if any.
func (m *model) clientOptions(opts ...option.RequestOption) []option.RequestOption {
	if m.httpClient == nil {
		return opts
	}
	client := m.httpClient
	if client == http.DefaultClient {
		copy := *client
		client = &copy
	}
	return append([]option.RequestOption{option.WithHTTPClient(client)}, opts...)
}

// vertexAuth invokes vertexsdk.WithGoogleAuth and converts any panic it raises
// into a returned error. The upstream SDK panics on misconfiguration (empty
// region, missing credentials, HTTP client setup failure); we honor the
// ai-sdk rule of never propagating panics across our API boundary.
func vertexAuth(ctx context.Context, location, projectID string) (option.RequestOption, error) {
	return recoverVertexAuth(func() option.RequestOption {
		return vertexGoogleAuth(ctx, location, projectID, vertexCloudPlatformScope)
	})
}

func recoverVertexAuth(auth func() option.RequestOption) (opt option.RequestOption, err error) {
	defer func() {
		if r := recover(); r != nil {
			switch v := r.(type) {
			case error:
				err = fmt.Errorf("anthropic vertex auth: %w", v)
			default:
				err = fmt.Errorf("anthropic vertex auth: %v", v)
			}
			opt = nil
		}
	}()
	return auth(), nil
}

func (m *model) SpecificationVersion() string               { return specVersion }
func (m *model) Provider() string                           { return m.providerName }
func (m *model) ModelID() string                            { return m.modelID }
func (m *model) SupportedURLs() map[string][]*regexp.Regexp { return nil }

func (m *model) DoStream(ctx context.Context, params provider.CallOptions) (*provider.StreamResult, error) {
	p, mapping, warnings, br, err := buildParamsWithCapabilities(m.resolveModel(m.modelID), params, true, m.capabilities)
	if err != nil {
		return nil, err
	}
	labelOpts, err := m.vertexLabelOptions(params.ProviderOptions)
	if err != nil {
		return nil, err
	}
	br.requestOptions = append(br.requestOptions, labelOpts...)

	citDocs := extractCitationDocuments(params.Prompt)
	var requestBody json.RawMessage
	var response *http.Response
	requestOpts := m.requestOptions(br, params.Headers)
	for _, beta := range p.Betas {
		requestOpts = append(requestOpts, option.WithHeaderAdd("anthropic-beta", string(beta)))
	}
	if !param.IsOmitted(p.UserProfileID) {
		requestOpts = append(requestOpts, option.WithHeader("anthropic-user-profile-id", p.UserProfileID.Value))
	}
	if !param.IsOmitted(p.WorkspaceID) {
		requestOpts = append(requestOpts, option.WithHeader("anthropic-workspace-id", p.WorkspaceID.Value))
	}
	requestOpts = append(requestOpts, option.WithMiddleware(captureRequestBody(&requestBody)), option.WithJSONSet("stream", true))
	streamCtx, cancel := context.WithCancel(ctx)
	var credentialFailure error
	requestOpts = m.withAuthToken(requestOpts, cancel, &credentialFailure)
	if err := m.client.Post(streamCtx, "v1/messages?beta=true", p, &response, requestOpts...); err != nil || credentialFailure != nil {
		cancel()
		if credentialFailure != nil {
			return nil, credentialFailure
		}
		return nil, wrapInitialStreamError(err, p)
	}
	items := pumpMessageStream(streamCtx, response, params.IncludeRawChunks)
	buffered, err := preflightMessageStream(streamCtx, items, p)
	if err != nil {
		cancel()
		return nil, err
	}

	ch := make(chan provider.StreamPart, 1)
	go func() {
		defer close(ch)
		defer cancel()
		consumeStream(ctx, items, buffered, ch, mapping, warnings, br.usesJsonResponseTool, citDocs, m.generateID, m.providerName, br.markCodeExecutionDynamic, flattenHeaders(response.Header))
	}()

	return &provider.StreamResult{Stream: ch, Request: &provider.RequestMetadata{Body: requestBody}, Response: &provider.ResponseHeaders{Headers: flattenHeaders(response.Header)}}, nil
}

func (m *model) DoGenerate(ctx context.Context, params provider.CallOptions) (*provider.GenerateResult, error) {
	p, mapping, warnings, br, err := buildParamsWithCapabilities(m.resolveModel(m.modelID), params, false, m.capabilities)
	if err != nil {
		return nil, err
	}
	labelOpts, err := m.vertexLabelOptions(params.ProviderOptions)
	if err != nil {
		return nil, err
	}
	br.requestOptions = append(br.requestOptions, labelOpts...)

	citDocs := extractCitationDocuments(params.Prompt)
	var requestBody json.RawMessage
	var response *http.Response
	var requestOpts []option.RequestOption
	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, context.DeadlineExceeded
		}
		requestOpts = append(requestOpts, option.WithRequestTimeout(remaining))
	}
	requestOpts = append(requestOpts, m.requestOptions(br, params.Headers)...)
	requestOpts = append(requestOpts, option.WithMiddleware(captureRequestBody(&requestBody)), option.WithResponseInto(&response))

	var credentialFailure error
	if m.authTokenFunc != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		requestOpts = m.withAuthToken(requestOpts, cancel, &credentialFailure)
	}
	msg, err := m.client.Beta.Messages.New(ctx, p, requestOpts...)
	if credentialFailure != nil {
		return nil, credentialFailure
	}
	if err != nil {
		return nil, wrapAPIError(err, "", p)
	}

	result, err := convertResponse(msg, mapping, br.usesJsonResponseTool, citDocs, m.generateID, m.providerName, br.markCodeExecutionDynamic)
	if err != nil {
		return nil, fmt.Errorf("converting response: %w", err)
	}
	result.Warnings = append(result.Warnings, warnings...)
	result.Request = &provider.RequestMetadata{Body: requestBody}
	result.Response.Headers = flattenHeaders(response.Header)
	result.Response.Body = json.RawMessage(msg.RawJSON())
	return result, nil
}

func (m *model) requestOptions(br buildResult, headers map[string]string) []option.RequestOption {
	opts := append([]option.RequestOption(nil), br.requestOptions...)
	opts = append(opts, m.requestOpts...)
	for key, value := range headers {
		if strings.EqualFold(key, "anthropic-beta") {
			opts = append(opts, option.WithHeaderAdd(key, value))
		} else {
			opts = append(opts, option.WithHeader(key, value))
		}
	}
	return append(opts, option.WithMiddleware(normalizeBetaHeaders))
}

func consumeStream(ctx context.Context, items <-chan messageStreamItem, buffered []messageStreamItem, ch chan<- provider.StreamPart, mapping toolNameMapping, warnings []provider.Warning, usesJsonResponseTool bool, citDocs []citationDocument, generateID func() string, providerName string, markCodeExecutionDynamic bool, responseHeaders map[string]string) {
	parts := make(chan provider.StreamPart, 1)
	go func() {
		defer close(parts)
		defer streamrecover.Recover(func() { parts <- streamrecover.Part() })
		consumeStreamParts(ctx, items, buffered, parts, mapping, warnings, usesJsonResponseTool, citDocs, generateID, providerName, markCodeExecutionDynamic, responseHeaders)
	}()
	var interruption interruptionTracker
	for {
		select {
		case <-ctx.Done():
			drainProviderStreamParts(parts)
			return
		case part, ok := <-parts:
			if !ok {
				if finish, interrupted := interruption.finish(); interrupted && ctx.Err() == nil {
					select {
					case ch <- finish:
					case <-ctx.Done():
					}
				}
				return
			}
			interruption.observe(part)
			select {
			case ch <- part:
			case <-ctx.Done():
				drainProviderStreamParts(parts)
				return
			}
		}
	}
}

func streamItemError(item messageStreamItem) *provider.APICallError {
	if item.errorFrame {
		return wrapStreamErrorFrame(item.err)
	}
	api := wrapAsAPICallError(item.err, "", nil)
	origin := provider.StreamErrorTransport
	if item.decodeErr {
		origin = provider.StreamErrorDecode
	}
	api.Stream = &provider.StreamErrorDetails{Origin: origin}
	return api
}

func drainProviderStreamParts(parts <-chan provider.StreamPart) {
	go func() {
		for range parts {
		}
	}()
}

func consumeStreamParts(ctx context.Context, items <-chan messageStreamItem, buffered []messageStreamItem, ch chan<- provider.StreamPart, mapping toolNameMapping, warnings []provider.Warning, usesJsonResponseTool bool, citDocs []citationDocument, generateID func() string, providerName string, markCodeExecutionDynamic bool, responseHeaders map[string]string) {
	ch <- provider.StreamPart{Type: provider.PartStreamStart, Warnings: warnings}

	adapter := &streamAdapter{
		blocks:                   make(map[int64]*blockState),
		mapping:                  mapping,
		serverToolCalls:          make(map[string]string),
		mcpToolCalls:             make(map[string]mcpToolCallInfo),
		usesJsonResponseTool:     usesJsonResponseTool,
		markCodeExecutionDynamic: markCodeExecutionDynamic,
		citationDocuments:        citDocs,
		generateID:               generateID,
		providerName:             providerName,
		responseHeaders:          responseHeaders,
	}

	handle := func(item messageStreamItem) bool {
		if item.hasRaw {
			ch <- provider.StreamPart{Type: provider.PartRaw, RawValue: item.rawValue}
		}
		if item.err != nil {
			part := provider.StreamPart{Type: provider.PartError, APICallError: streamItemError(item)}
			if !item.errorFrame {
				part.Disposition = provider.StreamFatalFailure
			}
			ch <- part
			return item.errorFrame
		}
		if item.event == nil {
			return true
		}
		if err := adapter.handleEvent(*item.event, ch); err != nil {
			ch <- provider.StreamPart{
				Type:        provider.PartError,
				Disposition: provider.StreamFatalFailure,
				APICallError: provider.NewAPICallError(provider.APICallErrorOptions{
					Message: fmt.Sprintf("handling stream event: %v", err),
					Cause:   err,
					Stream:  &provider.StreamErrorDetails{Origin: provider.StreamErrorDecode},
				}),
			}
			return false
		}
		return true
	}

	for _, item := range buffered {
		if !handle(item) {
			return
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case item, ok := <-items:
			if !ok || !handle(item) {
				return
			}
		}
	}
}
