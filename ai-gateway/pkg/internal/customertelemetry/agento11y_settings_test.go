package customertelemetry

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	authnlib "github.com/grafana/authlib/authn"
	"github.com/grafana/grafana-app-sdk/k8s"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/rest"
)

const (
	testSettingsNamespace = "stacks-101"
	testGenerationsOrigin = "https://generations.example.com"
	testOTLPOrigin        = "https://otlp.example.com"
	testServiceCAP        = "synthetic-service-cap"
	testErrorBody         = "synthetic-private-body"
)

var _ SnapshotResolver = (*AgentO11ySettings)(nil)

func testSettingsBody(namespace, generations, otlp string) string {
	id := strings.TrimPrefix(namespace, "stacks-")
	return fmt.Sprintf(`{"kind":"Settings","metadata":{"namespace":%q,"name":"instance"},
		"spec":{"enabled":true,"jsonData":{"tenantId":%q,"grafana_instance_id":%s,
		"agento11yApiURL":%q,"otlpGatewayUrl":%q},"secureJsonFields":{"token":true}}}`,
		namespace, id, id, generations, otlp)
}

func testSettingsHeaders(t *testing.T, r *http.Request) string {
	t.Helper()
	assert.Equal(t, http.MethodGet, r.Method)
	assert.Equal(t, "application/json", r.Header.Get("Accept"))
	parts := strings.Split(r.URL.Path, "/")
	if !assert.Len(t, parts, 8) {
		return ""
	}
	namespace := parts[5]
	assert.Equal(t, "/apis/grafana-agento11y-app/v0alpha1/namespaces/"+namespace+"/app/instance", r.URL.RequestURI())
	assert.Equal(t, "Bearer signed-"+namespace, r.Header.Get("Authorization"))
	assert.Equal(t, "signed-"+namespace, r.Header.Get("X-Access-Token"))
	assert.Empty(t, r.Header.Get("X-Grafana-Id"))
	return namespace
}

func testSettingsSigner(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	assert.Equal(t, http.MethodPost, r.Method)
	assert.Equal(t, "/v1/sign-access-token", r.URL.RequestURI())
	assert.Equal(t, "Bearer "+testServiceCAP, r.Header.Get("Authorization"))
	assert.Empty(t, r.Header.Get("X-Access-Token"))
	assert.Equal(t, "0", r.Header.Get("X-Org-ID"))
	assert.JSONEq(t, `[{"type":"system","identifier":"system"}]`, r.Header.Get("X-Realms"))
	var request authnlib.TokenExchangeRequest
	if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&request)) {
		http.Error(w, "", http.StatusBadRequest)
		return
	}
	assert.Equal(t, []string{"grafana-agento11y-app"}, request.Audiences)
	assert.Contains(t, []string{"stacks-101", "stacks-202"}, request.Namespace)
	assert.Empty(t, request.SubjectToken)
	assert.Nil(t, request.Subject)
	if assert.NotNil(t, request.ExpiresIn) {
		assert.Equal(t, 120, *request.ExpiresIn)
	}
	_, _ = fmt.Fprintf(w, `{"data":{"token":%q}}`, "signed-"+request.Namespace)
}

func testSettingsOptions(t *testing.T, router, signer http.HandlerFunc) AgentO11ySettingsOptions {
	t.Helper()
	if signer == nil {
		signer = func(w http.ResponseWriter, r *http.Request) { testSettingsSigner(t, w, r) }
	}
	serve := func(handler http.HandlerFunc) (string, rest.TLSClientConfig) {
		server := httptest.NewTLSServer(handler)
		t.Cleanup(server.Close)
		cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
		return server.URL, rest.TLSClientConfig{CAData: cert}
	}
	routerURL, routerTLS := serve(router)
	signerURL, signerTLS := serve(signer)
	return AgentO11ySettingsOptions{
		Router:    rest.Config{Host: routerURL, TLSClientConfig: routerTLS, BearerToken: "ignored-ambient-token"},
		Signer:    authnlib.TokenExchangeConfig{TokenExchangeURL: signerURL + "/v1/sign-access-token", Token: testServiceCAP},
		SignerTLS: signerTLS,
		AllowedOrigins: map[Signal][]string{
			SignalGenerations: {testGenerationsOrigin},
			SignalTraces:      {testOTLPOrigin},
			SignalMetrics:     {testOTLPOrigin},
		},
		ResolveReference: func(_ context.Context, s Stack, signal Signal) (CredentialRef, bool, error) {
			return CredentialRef{Name: s.Namespace() + "/" + string(signal), Version: "host-version"}, true, nil
		},
		Timeout: 5 * time.Second, Validity: time.Minute,
	}
}

func TestAgentO11ySettings_ResolveSnapshots(t *testing.T) {
	options := testSettingsOptions(t, func(w http.ResponseWriter, r *http.Request) {
		ns := testSettingsHeaders(t, r)
		_, _ = io.WriteString(w, testSettingsBody(ns, testGenerationsOrigin, testOTLPOrigin+"/"))
	}, nil)
	resolver, err := NewAgentO11ySettings(options)
	require.NoError(t, err)
	options.AllowedOrigins[SignalGenerations][0] = "https://untrusted.example.com"

	first, second := testStack(t, testSettingsNamespace), testStack(t, "stacks-202")
	now := time.Now()
	var wg sync.WaitGroup
	for stack, other := range map[Stack]Stack{first: second, second: first} {
		wg.Go(func() {
			ctx := k8s.ContextWithIDToken(t.Context(), "ignored-caller-token")
			destinations, policy, err := resolver.ResolveSnapshots(ctx, stack, now)
			if !assert.NoError(t, err) {
				return
			}
			assert.Equal(t, now.Add(options.Validity), destinations.ValidUntil())
			assert.Equal(t, destinations.ValidUntil(), policy.ValidUntil())
			for signal, endpoint := range map[Signal]string{SignalGenerations: testGenerationsOrigin, SignalTraces: testOTLPOrigin + otlpPath(SignalTraces), SignalMetrics: testOTLPOrigin + otlpPath(SignalMetrics)} {
				dest, ok := RecordingDestination(stack, destinations, policy, signal, now)
				assert.True(t, ok)
				assert.Equal(t, Destination{Endpoint: endpoint, IngestionIdentity: strings.TrimPrefix(stack.Namespace(), "stacks-"),
					Credential: CredentialRef{Name: stack.Namespace() + "/" + string(signal), Version: "host-version"}}, dest)
				_, ok = RecordingDestination(other, destinations, policy, signal, now)
				assert.False(t, ok)
			}
			assert.Equal(t, CaptureMetadataOnly, policy.Capture(stack, SignalGenerations, now))
			assert.False(t, policy.Allows(stack, SignalLogs, now))
		})
	}
	wg.Wait()
}

func TestAgentO11ySettings_ResponseClassification(t *testing.T) {
	valid := testSettingsBody(testSettingsNamespace, testGenerationsOrigin, testOTLPOrigin)
	for _, tc := range []struct {
		name   string
		status int
		body   string
		err    error
	}{
		{name: "disabled", status: 200, body: `{"kind":"Settings","spec":{"enabled":false}}`},
		{name: "absent", status: 404, body: `{"kind":"Status","code":404,"reason":"NotFound","details":{"group":"grafana-agento11y-app","kind":"app","name":"instance"}}`, err: ErrResolutionAbsent},
		{name: "unverified 404", status: 404, body: testErrorBody, err: ErrSettingsNotFound},
		{name: "other 404", status: 404, body: `{"kind":"Status","code":404,"reason":"NotFound","details":{"group":"other","kind":"app","name":"instance"}}`, err: ErrSettingsNotFound},
		{name: "401", status: 401, body: testErrorBody, err: ErrResolutionDenied},
		{name: "403", status: 403, body: testErrorBody, err: ErrResolutionDenied},
		{name: "429", status: 429, body: testErrorBody, err: ErrSettingsUnavailable},
		{name: "500", status: 500, body: testErrorBody, err: ErrSettingsUnavailable},
		{name: "500 with denial text", status: 500, body: ErrResolutionDenied.Error(), err: ErrSettingsUnavailable},
		{name: "wrong kind", status: 200, body: strings.Replace(valid, `"Settings"`, `"Status"`, 1), err: ErrSnapshot},
		{name: "wrong singleton", status: 200, body: strings.Replace(valid, `"instance"`, `"other"`, 1), err: ErrSnapshot},
		{name: "wrong namespace", status: 200, body: strings.Replace(valid, `"stacks-101"`, `"stacks-202"`, 1), err: ErrStack},
		{name: "wrong tenant", status: 200, body: strings.Replace(valid, `"101"`, `"202"`, 1), err: ErrStack},
		{name: "wrong instance", status: 200, body: strings.Replace(valid, `:101,`, `:202,`, 1), err: ErrStack},
		{name: "absent instance", status: 200, body: strings.Replace(valid, `"grafana_instance_id":101,`, "", 1), err: ErrSnapshot},
		{name: "absent tenant", status: 200, body: strings.Replace(valid, `"tenantId":"101",`, "", 1), err: ErrSnapshot},
		{name: "disabled with unused IDs", status: 200, body: `{"kind":"Settings","spec":{"enabled":false,"jsonData":{"tenantId":true}}}`},
		{name: "missing instance", status: 200, body: strings.Replace(valid, `:101,`, `:null,`, 1), err: ErrSnapshot},
		{name: "null enabled", status: 200, body: strings.Replace(valid, `true`, `null`, 1), err: ErrSnapshot},
		{name: "missing enabled", status: 200, body: `{"kind":"Settings","spec":{}}`, err: ErrSnapshot},
		{name: "string enabled", status: 200, body: strings.Replace(valid, `true`, `"true"`, 1), err: ErrSnapshot},
		{name: "missing URL", status: 200, body: testSettingsBody(testSettingsNamespace, testGenerationsOrigin, ""), err: ErrDestination},
		{name: "wrong URL type", status: 200, body: strings.Replace(valid, `"`+testOTLPOrigin+`"`, `{}`, 1), err: ErrSnapshot},
		{name: "malformed JSON", status: 200, body: valid + testErrorBody, err: ErrSnapshot},
		{name: "large JSON", status: 200, body: valid + strings.Repeat(" ", settingsLimit), err: ErrSnapshot},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := testSettingsOptions(t, func(w http.ResponseWriter, r *http.Request) {
				testSettingsHeaders(t, r)
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}, nil)
			options.ResolveReference = func(context.Context, Stack, Signal) (CredentialRef, bool, error) {
				t.Error("reference lookup was not expected")
				return CredentialRef{}, false, nil
			}
			if tc.err == ErrDestination {
				options.AllowedOrigins = map[Signal][]string{SignalTraces: {testOTLPOrigin}}
			}
			resolver, err := NewAgentO11ySettings(options)
			require.NoError(t, err)
			stack, now := testStack(t, testSettingsNamespace), time.Now()
			destinations, policy, err := resolver.ResolveSnapshots(t.Context(), stack, now)
			if tc.err != nil {
				require.ErrorIs(t, err, tc.err)
				assert.NotContains(t, err.Error(), testErrorBody)
				assert.NotContains(t, err.Error(), testServiceCAP)
			} else {
				require.NoError(t, err)
				assert.NotEmpty(t, policy.Revision())
				assert.Equal(t, now.Add(options.Validity), destinations.ValidUntil())
			}
			for _, signal := range []Signal{SignalGenerations, SignalTraces, SignalMetrics, SignalLogs} {
				assert.False(t, policy.Allows(stack, signal, now))
				_, ok := destinations.Lookup(stack, signal, now)
				assert.False(t, ok)
			}
		})
	}
}

func TestAgentO11ySettings_ReferencesAndEgress(t *testing.T) {
	for _, tc := range []struct {
		name      string
		url       string
		ref       CredentialRef
		available bool
		err       error
	}{
		{name: "missing reference", url: testOTLPOrigin},
		{name: "reference without version", url: testOTLPOrigin, available: true, ref: CredentialRef{Name: "managed"}, err: ErrDestination},
		{name: "valid host reference", url: testOTLPOrigin + "/", available: true, ref: CredentialRef{Name: "managed", Version: "new"}},
		{name: "untrusted", url: "https://attacker.example.com", err: ErrDestination},
		{name: "wrong signal origin", url: testGenerationsOrigin, err: ErrDestination},
		{name: "wrong port", url: testOTLPOrigin + ":444", err: ErrDestination},
		{name: "HTTP", url: "http://otlp.example.com", err: ErrDestination},
		{name: "userinfo", url: "https://secret@otlp.example.com", err: ErrDestination},
		{name: "path", url: testOTLPOrigin + "/custom", err: ErrDestination},
		{name: "query", url: testOTLPOrigin + "?private=1", err: ErrDestination},
		{name: "fragment", url: testOTLPOrigin + "#private", err: ErrDestination},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := testSettingsOptions(t, func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, testSettingsBody(testSettingsHeaders(t, r), "", tc.url))
			}, nil)
			options.AllowedOrigins = map[Signal][]string{SignalMetrics: {testOTLPOrigin}}
			options.ResolveReference = func(_ context.Context, stack Stack, signal Signal) (CredentialRef, bool, error) {
				assert.Equal(t, testSettingsNamespace, stack.Namespace())
				assert.Equal(t, SignalMetrics, signal)
				return tc.ref, tc.available, nil
			}
			resolver, err := NewAgentO11ySettings(options)
			require.NoError(t, err)
			stack, now := testStack(t, testSettingsNamespace), time.Now()
			destinations, policy, err := resolver.ResolveSnapshots(t.Context(), stack, now)
			if tc.err != nil {
				require.ErrorIs(t, err, tc.err)
				return
			}
			require.NoError(t, err)
			dest, ok := RecordingDestination(stack, destinations, policy, SignalMetrics, now)
			assert.Equal(t, tc.available, ok)
			assert.Equal(t, tc.ref, dest.Credential)
			assert.False(t, policy.Allows(stack, SignalGenerations, now))
		})
	}
}

func TestAgentO11ySettings_TransportFailure(t *testing.T) {
	for _, stage := range []string{"signer", "router"} {
		for _, fault := range []string{"redirect", "cross-origin redirect", "denied", "timeout", "canceled"} {
			t.Run(stage+"/"+fault, func(t *testing.T) {
				started := make(chan struct{}, 1)
				var redirected atomic.Int64
				var redirectOrigin string
				if fault == "cross-origin redirect" {
					target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
						redirected.Add(1)
						w.WriteHeader(http.StatusBadRequest)
					}))
					t.Cleanup(target.Close)
					redirectOrigin = target.URL
				}
				bad := func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/redirected" {
						redirected.Add(1)
						http.Error(w, "", http.StatusBadRequest)
						return
					}
					switch fault {
					case "timeout", "canceled":
						started <- struct{}{}
						_, _ = io.Copy(io.Discard, r.Body)
						<-r.Context().Done()
					case "redirect", "cross-origin redirect":
						http.Redirect(w, r, redirectOrigin+"/redirected", http.StatusTemporaryRedirect)
					case "denied":
						http.Error(w, testErrorBody, http.StatusForbidden)
					}
				}
				router := func(w http.ResponseWriter, r *http.Request) {
					t.Error("router received a request after signer failure")
					w.WriteHeader(http.StatusBadRequest)
				}
				var signer http.HandlerFunc = bad
				if stage == "router" {
					router, signer = bad, nil
				}
				options := testSettingsOptions(t, router, signer)
				if fault == "timeout" {
					options.Timeout = 250 * time.Millisecond
				}
				resolver, err := NewAgentO11ySettings(options)
				require.NoError(t, err)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if fault == "canceled" {
					go func() {
						select {
						case <-started:
							cancel()
						case <-ctx.Done():
						}
					}()
				}
				_, _, err = resolver.ResolveSnapshots(ctx, testStack(t, testSettingsNamespace), time.Now())
				require.ErrorIs(t, err, map[string]error{
					"redirect": ErrSettingsUnavailable, "cross-origin redirect": ErrSettingsUnavailable,
					"denied": ErrResolutionDenied, "timeout": context.DeadlineExceeded, "canceled": context.Canceled,
				}[fault])
				assert.NotContains(t, err.Error(), testErrorBody)
				assert.Zero(t, redirected.Load())
			})
		}
	}
}

func TestAgentO11ySettings_RejectsUntrustedConfiguration(t *testing.T) {
	options := testSettingsOptions(t, func(http.ResponseWriter, *http.Request) {
		t.Error("invalid identity must be rejected before HTTP")
	}, func(http.ResponseWriter, *http.Request) {
		t.Error("invalid identity must be rejected before signing")
	})
	resolver, err := NewAgentO11ySettings(options)
	require.NoError(t, err)
	for _, namespace := range []string{"", "default", "stacks-0", "stacks-0101", "stacks-101/../202", "stacks-101%2f202"} {
		_, _, err := resolver.ResolveSnapshots(t.Context(), Stack{namespace: namespace}, time.Now())
		assert.ErrorIs(t, err, ErrStack)
	}
	options.Router.Insecure = true
	_, err = NewAgentO11ySettings(options)
	assert.ErrorIs(t, err, ErrSettingsOptions)
	options.Router.Insecure = false
	options.AllowedOrigins[SignalLogs] = []string{testOTLPOrigin}
	_, err = NewAgentO11ySettings(options)
	assert.ErrorIs(t, err, ErrSettingsOptions)
}

func TestAgentO11ySettings_RequiresTrustedRouterCertificate(t *testing.T) {
	options := testSettingsOptions(t, func(http.ResponseWriter, *http.Request) {
		t.Error("request reached a router with an untrusted certificate")
	}, nil)
	options.Router.CAData = nil
	resolver, err := NewAgentO11ySettings(options)
	require.NoError(t, err)
	_, _, err = resolver.ResolveSnapshots(t.Context(), testStack(t, testSettingsNamespace), time.Now())
	require.ErrorIs(t, err, ErrSettingsUnavailable)
	assert.NotContains(t, err.Error(), options.Router.Host)
}

func TestAgentO11ySettings_EquivalentIDs(t *testing.T) {
	const first = "9007199254740992"
	const next = "9007199254740993"
	const maximum = "18446744073709551615"
	now := time.Now()
	resolve := func(t *testing.T, namespaceID, tenant, instance string) (Destinations, Policy, error) {
		t.Helper()
		namespace := "stacks-" + namespaceID
		options := testSettingsOptions(t, func(w http.ResponseWriter, r *http.Request) {
			body := testSettingsBody(testSettingsHeaders(t, r), testGenerationsOrigin, testOTLPOrigin)
			ids := fmt.Sprintf(`"tenantId":%s,"grafana_instance_id":%s`, tenant, instance)
			body = strings.Replace(body, fmt.Sprintf(`"tenantId":%q,"grafana_instance_id":%s`, namespaceID, namespaceID), ids, 1)
			_, _ = io.WriteString(w, body)
		}, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprintf(w, `{"data":{"token":%q}}`, "signed-"+namespace)
		})
		resolver, err := NewAgentO11ySettings(options)
		require.NoError(t, err)
		stack := testStack(t, namespace)
		return resolver.ResolveSnapshots(t.Context(), stack, now)
	}
	invalid := func(t *testing.T, namespaceID, tenant, instance string, want error) {
		t.Helper()
		_, _, err := resolve(t, namespaceID, tenant, instance)
		require.ErrorIs(t, err, want)
	}
	for _, id := range []string{first, next, maximum} {
		canonicalDest, canonicalPolicy, err := resolve(t, id, fmt.Sprintf("%q", id), id)
		require.NoError(t, err)
		stack := testStack(t, "stacks-"+id)
		for _, signal := range []Signal{SignalGenerations, SignalMetrics, SignalTraces} {
			d, ok := RecordingDestination(stack, canonicalDest, canonicalPolicy, signal, now)
			require.True(t, ok)
			assert.Equal(t, id, d.IngestionIdentity)
		}
		for _, tenant := range []string{id, fmt.Sprintf("%q", id)} {
			for _, instance := range []string{id, fmt.Sprintf("%q", id)} {
				t.Run(tenant+"/"+instance, func(t *testing.T) {
					d, p, err := resolve(t, id, tenant, instance)
					require.NoError(t, err)
					assert.Equal(t, canonicalDest, d)
					assert.Equal(t, canonicalPolicy, p)
				})
			}
		}
	}
	t.Run("wrong tenant", func(t *testing.T) { invalid(t, first, next, first, ErrStack) })
	t.Run("wrong instance", func(t *testing.T) { invalid(t, next, next, first, ErrStack) })
	for _, bad := range []string{"0", "-1", `"+1"`, `" 1"`, `"1 "`, `"01"`, "1.0", "1e2", "null", "true", "18446744073709551616", `"18446744073709551616"`} {
		t.Run("invalid tenant/"+bad, func(t *testing.T) { invalid(t, first, bad, first, ErrSnapshot) })
		t.Run("invalid instance/"+bad, func(t *testing.T) { invalid(t, first, first, bad, ErrSnapshot) })
	}
}
