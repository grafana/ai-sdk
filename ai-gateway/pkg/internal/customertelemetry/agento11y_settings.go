package customertelemetry

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	authnlib "github.com/grafana/authlib/authn"
	"github.com/grafana/grafana-app-sdk/k8s"
	"k8s.io/client-go/rest"
)

const (
	agentO11yGroup = "grafana-agento11y-app"
	settingsName   = "instance"
	settingsLimit  = 64 << 10
)

var (
	// ErrSettingsOptions means the host settings reader configuration is invalid.
	ErrSettingsOptions = errors.New("customertelemetry: invalid AgentO11y settings options")
	// ErrSettingsNotFound means the API did not identify the singleton as missing.
	ErrSettingsNotFound = errors.New("customertelemetry: AgentO11y settings route not found")
	// ErrSettingsUnavailable means the read failed without a usable observation.
	ErrSettingsUnavailable = errors.New("customertelemetry: AgentO11y settings unavailable")
)

// AgentO11ySettingsOptions configures a service-authenticated read and trusted
// destination origins. Configure only the signals the host supports. Origins
// pin exact HTTPS hosts and ports for the direct generations API or Cloud OTLP
// gateway as appropriate. No network requests are made to destination origins.
type AgentO11ySettingsOptions struct {
	Router           rest.Config
	Signer           authnlib.TokenExchangeConfig
	SignerTLS        rest.TLSClientConfig
	AllowedOrigins   map[Signal][]string
	ResolveReference func(context.Context, Stack, Signal) (CredentialRef, bool, error)
	Timeout          time.Duration
	Validity         time.Duration
}

// AgentO11ySettings resolves destination and policy snapshots from the
// namespace-scoped App Platform settings singleton using Gateway service auth.
type AgentO11ySettings struct {
	router           *http.Client
	signer           *http.Client
	routerOrigin     string
	exchanger        *authnlib.TokenExchangeClient
	allowed          map[Signal]map[string]bool
	resolveReference func(context.Context, Stack, Signal) (CredentialRef, bool, error)
	timeout          time.Duration
	otelGenerations  bool
	validity         time.Duration
}

// NewAgentO11ySettings creates a read-only resolver. Router contributes only
// its endpoint and TLS trust. The signer gets the host's service CAP and
// exchanges it for a short-lived token scoped to the requested namespace.
func NewAgentO11ySettings(options AgentO11ySettingsOptions) (*AgentO11ySettings, error) {
	return newAgentO11ySettings(options, false)
}

func newAgentO11ySettings(options AgentO11ySettingsOptions, otelGenerations bool) (*AgentO11ySettings, error) {
	routerOrigin, ok := httpsOrigin(options.Router.Host)
	signerURL, err := url.Parse(options.Signer.TokenExchangeURL)
	if !ok || err != nil || signerURL.Hostname() == "" ||
		(signerURL.Scheme != "https" && signerURL.Scheme != "http") ||
		signerURL.User != nil || strings.ContainsAny(options.Signer.TokenExchangeURL, "?#") ||
		options.ResolveReference == nil || len(options.AllowedOrigins) == 0 ||
		options.Timeout <= 0 || options.Validity <= 0 {
		return nil, ErrSettingsOptions
	}

	allowed := make(map[Signal]map[string]bool, len(options.AllowedOrigins))
	for signal, origins := range options.AllowedOrigins {
		if !agentO11ySignal(signal) || len(origins) == 0 {
			return nil, ErrSettingsOptions
		}
		allowed[signal] = make(map[string]bool, len(origins))
		for _, raw := range origins {
			origin, ok := httpsOrigin(raw)
			if !ok {
				return nil, ErrSettingsOptions
			}
			allowed[signal][origin] = true
		}
	}
	router, err := settingsHTTPClient(options.Router.TLSClientConfig)
	if err != nil {
		return nil, err
	}
	signer, err := settingsHTTPClient(options.SignerTLS)
	if err != nil {
		return nil, err
	}
	signer.Transport = settingsSignerTransport{signer.Transport}
	exchanger, err := authnlib.NewTokenExchangeClient(options.Signer, authnlib.WithHTTPClient(signer))
	if err != nil {
		return nil, ErrSettingsOptions
	}
	return &AgentO11ySettings{router: router, signer: signer, routerOrigin: routerOrigin, exchanger: exchanger,
		allowed: allowed, resolveReference: options.ResolveReference, otelGenerations: otelGenerations, timeout: options.Timeout,
		validity: options.Validity}, nil
}

func settingsHTTPClient(trust rest.TLSClientConfig) (*http.Client, error) {
	if trust.Insecure {
		return nil, ErrSettingsOptions
	}
	tlsConfig, err := rest.TLSConfigFor(&rest.Config{TLSClientConfig: rest.TLSClientConfig{
		CAFile: trust.CAFile, CAData: trust.CAData, ServerName: trust.ServerName,
	}})
	if err != nil {
		return nil, ErrSettingsOptions
	}
	transport := &http.Transport{
		DialContext:       (&net.Dialer{KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:   tlsConfig,
		ForceAttemptHTTP2: true,
		MaxIdleConns:      8,
		IdleConnTimeout:   90 * time.Second,
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}, nil
}

type deniedSignerResponse struct{}

func (deniedSignerResponse) Read([]byte) (int, error) { return 0, ErrResolutionDenied }

type settingsSignerTransport struct{ next http.RoundTripper }

func (t settingsSignerTransport) CloseIdleConnections() {
	if transport, ok := t.next.(interface{ CloseIdleConnections() }); ok {
		transport.CloseIdleConnections()
	}
}

func (t settingsSignerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	response, err := t.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	body := io.LimitReader(response.Body, settingsLimit)
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		body = deniedSignerResponse{}
	}
	response.Body = struct {
		io.Reader
		io.Closer
	}{body, response.Body}
	return response, nil
}

type settingsServiceContext struct{ context.Context }

func (settingsServiceContext) Value(any) any { return nil }

func (r *AgentO11ySettings) exchange(ctx context.Context, audiences []string, namespace string) (string, error) {
	lifetime := 120
	token, err := r.exchanger.Exchange(ctx, authnlib.TokenExchangeRequest{
		Audiences: audiences, Namespace: namespace, ExpiresIn: &lifetime,
	})
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if errors.Is(err, ErrResolutionDenied) {
		return "", ErrResolutionDenied
	}
	if err != nil || token == nil || strings.TrimSpace(token.Token) == "" {
		return "", ErrSettingsUnavailable
	}
	return token.Token, nil
}

type agentO11ySettingsResponse struct {
	Kind     string `json:"kind"`
	Metadata struct {
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	} `json:"metadata"`
	Spec struct {
		Enabled  *bool `json:"enabled"`
		JSONData struct {
			TenantID     json.RawMessage `json:"tenantId"`
			InstanceID   json.RawMessage `json:"grafana_instance_id"`
			AgentO11yURL string          `json:"agento11yApiURL"`
			OTLPURL      string          `json:"otlpGatewayUrl"`
		} `json:"jsonData"`
	} `json:"spec"`
}

func (r *AgentO11ySettings) read(ctx context.Context, namespace string) (agentO11ySettingsResponse, error) {
	var settings agentO11ySettingsResponse
	config, err := k8s.NewTokenExchangeRestConfig(k8s.TokenExchangeCredentials{ExchangerFunc: r.exchange},
		k8s.RemoteServiceTarget{Host: r.routerOrigin, Audiences: []string{agentO11yGroup}, Namespace: namespace})
	if err != nil {
		return settings, ErrSettingsOptions
	}
	client := *r.router
	client.Transport = config.WrapTransport(client.Transport)
	path := "/apis/" + agentO11yGroup + "/v0alpha1/namespaces/" + namespace + "/app/" + settingsName
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, config.Host+path, nil)
	if err != nil {
		return settings, ErrSettingsOptions
	}
	req.Header.Set("Accept", "application/json")

	response, err := client.Do(req)
	if ctx.Err() != nil {
		if response != nil {
			_ = response.Body.Close()
		}
		return settings, ctx.Err()
	}
	if err != nil {
		if errors.Is(err, ErrResolutionDenied) {
			return settings, ErrResolutionDenied
		}
		return settings, ErrSettingsUnavailable
	}
	defer func() { _ = response.Body.Close() }()
	switch response.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return settings, fmt.Errorf("%w: settings HTTP %d", ErrResolutionDenied, response.StatusCode)
	case http.StatusOK, http.StatusNotFound:
	default:
		return settings, fmt.Errorf("%w: settings HTTP %d", ErrSettingsUnavailable, response.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, settingsLimit+1))
	if ctx.Err() != nil {
		return settings, ctx.Err()
	}
	if err != nil {
		return settings, ErrSettingsUnavailable
	}
	if response.StatusCode == http.StatusNotFound {
		if singletonMissing(body) {
			return settings, ErrResolutionAbsent
		}
		return settings, fmt.Errorf("%w: %w", ErrSnapshot, ErrSettingsNotFound)
	}
	if len(body) > settingsLimit || json.Unmarshal(body, &settings) != nil ||
		settings.Kind != "Settings" || settings.Spec.Enabled == nil ||
		(settings.Metadata.Name != "" && settings.Metadata.Name != settingsName) {
		return settings, ErrSnapshot
	}
	if settings.Metadata.Namespace != "" && settings.Metadata.Namespace != namespace {
		return settings, ErrStack
	}
	return settings, nil
}

func singletonMissing(body []byte) bool {
	var status struct {
		Kind    string `json:"kind"`
		Reason  string `json:"reason"`
		Code    int    `json:"code"`
		Details struct {
			Group string `json:"group"`
			Kind  string `json:"kind"`
			Name  string `json:"name"`
		} `json:"details"`
	}
	return len(body) <= settingsLimit && json.Unmarshal(body, &status) == nil &&
		status.Kind == "Status" && status.Reason == "NotFound" && status.Code == http.StatusNotFound &&
		status.Details.Group == agentO11yGroup && status.Details.Kind == "app" && status.Details.Name == settingsName
}

// ResolveSnapshots reads one authorized stack. Missing write references omit
// the affected signal. Every other enabled signal requires matching IDs and
// an allowed endpoint. The lookup start defines the hard validity bound.
func (r *AgentO11ySettings) ResolveSnapshots(ctx context.Context, stack Stack, now time.Time) (Destinations, Policy, error) {
	namespace := stack.Namespace()
	instance := strings.TrimPrefix(namespace, "stacks-")
	id, err := strconv.ParseUint(instance, 10, 64)
	if err != nil || id == 0 || namespace != "stacks-"+strconv.FormatUint(id, 10) {
		return Destinations{}, Policy{}, ErrStack
	}
	ctx, cancel := context.WithTimeout(settingsServiceContext{ctx}, r.timeout)
	defer cancel()
	settings, err := r.read(ctx, namespace)
	if err != nil {
		return Destinations{}, Policy{}, err
	}
	d := DestinationInput{Namespace: namespace, ValidUntil: now.Add(r.validity), Signals: make(map[Signal]Destination)}
	p := PolicyInput{Namespace: namespace, ValidUntil: d.ValidUntil, Preference: PreferenceAbsent,
		Eligibility: make(map[Signal]Eligibility), ServiceAllowed: make(map[Signal]bool)}
	if !*settings.Spec.Enabled {
		for signal := range r.allowed {
			p.Eligibility[signal] = EligibilityIneligible
		}
	} else if err := r.mapEnabled(ctx, stack, instance, settings, &d, &p); err != nil {
		return Destinations{}, Policy{}, err
	}
	if err := ctx.Err(); err != nil {
		return Destinations{}, Policy{}, err
	}

	d.Revision = settingsRevision(d.Signals)
	p.Revision = settingsRevision(p.Eligibility, p.ServiceAllowed)
	destinations, err := NewDestinations(stack, d, now)
	if err != nil {
		return Destinations{}, Policy{}, err
	}
	policy, err := NewPolicy(stack, p, now)
	return destinations, policy, err
}

func (r *AgentO11ySettings) mapEnabled(ctx context.Context, stack Stack, instance string, settings agentO11ySettingsResponse, d *DestinationInput, p *PolicyInput) error {
	data := settings.Spec.JSONData
	instanceID, okInstance := canonicalSettingsID(data.InstanceID)
	tenantID, okTenant := canonicalSettingsID(data.TenantID)
	if !okInstance || !okTenant {
		return ErrSnapshot
	}
	if instanceID != instance || tenantID != instance {
		return ErrStack
	}
	for _, signal := range []Signal{SignalGenerations, SignalTraces, SignalMetrics} {
		origins, supported := r.allowed[signal]
		if !supported {
			continue
		}
		endpoint := data.OTLPURL
		path := otlpPath(signal)
		if signal == SignalGenerations && !r.otelGenerations {
			path = ""
			endpoint = data.AgentO11yURL
		}
		origin, valid := httpsOrigin(endpoint)
		if !valid || !origins[origin] {
			return ErrDestination
		}
		p.Eligibility[signal] = EligibilityEligible
		ref, allowed, err := r.resolveReference(ctx, stack, signal)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		switch {
		case errors.Is(err, ErrResolutionDenied):
			return ErrResolutionDenied
		case err != nil:
			return ErrSettingsUnavailable
		case allowed:
			p.ServiceAllowed[signal] = true
			d.Signals[signal] = Destination{Endpoint: origin + path, IngestionIdentity: instance, Credential: ref}
		}
	}
	return nil
}

func (r *AgentO11ySettings) closeIdleConnections() {
	r.router.CloseIdleConnections()
	r.signer.CloseIdleConnections()
}

func canonicalSettingsID(raw json.RawMessage) (string, bool) {
	value := string(raw)
	if len(raw) > 0 && raw[0] == '"' {
		if err := json.Unmarshal(raw, &value); err != nil {
			return "", false
		}
	}
	id, err := strconv.ParseUint(value, 10, 64)
	return value, err == nil && id != 0 && strconv.FormatUint(id, 10) == value
}

func agentO11ySignal(signal Signal) bool {
	return signal == SignalGenerations || signal == SignalTraces || signal == SignalMetrics
}

func httpsOrigin(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.Opaque != "" || strings.ContainsAny(raw, "?#%") || (u.Path != "" && u.Path != "/") {
		return "", false
	}
	if port := u.Port(); port != "" || strings.HasSuffix(u.Host, ":") {
		number, err := strconv.ParseUint(port, 10, 16)
		if err != nil || number == 0 || port != strconv.FormatUint(number, 10) {
			return "", false
		}
	}
	return "https://" + strings.ToLower(u.Host), true
}

func settingsRevision(values ...any) string {
	encoded, _ := json.Marshal(values)
	return fmt.Sprintf("%x", sha256.Sum256(encoded))
}
