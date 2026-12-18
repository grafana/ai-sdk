package anthropic

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

func TestVertexCredentialWait_CancelCaller(t *testing.T) {
	for _, mode := range []struct {
		name string
		adc  bool
	}{{"explicit", false}, {"adc_with_client", true}} {
		t.Run(mode.name, func(t *testing.T) {
			key := serviceAccountKey(t, nil)
			if mode.adc {
				setVertexADCFile(t, key)
			}
			for _, tc := range []struct {
				name   string
				cancel int
			}{{"leader", 0}, {"follower", 1}} {
				t.Run(tc.name, func(t *testing.T) {
					testVertexCredentialWait(t, mode.adc, key, tc.cancel)
				})
			}
		})
	}
}

func testVertexCredentialWait(t *testing.T, adc bool, key []byte, canceled int) {
	t.Helper()
	const testTimeout = 3 * time.Second
	const promptTimeout = 250 * time.Millisecond
	entered := make(chan string, 2)
	started := make(chan context.Context, 2)
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	var exchanges, inferences atomic.Int32
	fake := &fakeVertex{}
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == fakeTokenURL {
			exchanges.Add(1)
			started <- r.Context()
			select {
			case <-release:
			case <-r.Context().Done():
				_ = r.Body.Close()
				return nil, r.Context().Err()
			}
		} else {
			inferences.Add(1)
		}
		return fake.RoundTrip(r)
	})}
	opts := []Option{WithHTTPClient(client), WithRequestOptions(option.WithMaxRetries(0), option.WithMiddleware(func(r *http.Request, next option.MiddlewareNext) (*http.Response, error) {
		if label := r.Header.Get("X-Test-Attempt"); label != "" {
			entered <- label
		}
		return next(r)
	}))}
	var m provider.LanguageModel
	var err error
	if adc {
		m, err = NewVertex(t.Context(), "us-east5", "configured-project", "claude-sonnet-4-5", opts...)
	} else {
		m, err = NewVertexWithCredentials(t.Context(), "us-east5", "configured-project", "claude-sonnet-4-5", key, opts...)
	}
	require.NoError(t, err)
	begin := func(label string) (context.CancelFunc, <-chan error) {
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		done := make(chan error, 1)
		go func() {
			call := helloCall()
			call.Headers = map[string]string{"X-Test-Attempt": label}
			_, err := m.DoGenerate(ctx, call)
			done <- err
		}()
		select {
		case got := <-entered:
			require.Equal(t, label, got)
		case <-time.After(testTimeout):
			require.FailNow(t, "model attempt did not enter request middleware")
		}
		return cancel, done
	}
	cancelLeader, leader := begin("leader")
	var tokenCtx context.Context
	select {
	case tokenCtx = <-started:
	case <-time.After(testTimeout):
		require.FailNow(t, "token exchange did not start")
	}
	cancelFollower, follower := begin("follower")
	cancel := []context.CancelFunc{cancelLeader, cancelFollower}[canceled]
	done := []<-chan error{leader, follower}
	cancel()
	var returned bool
	select {
	case err := <-done[canceled]:
		returned = true
		assert.ErrorIs(t, err, context.Canceled)
	case <-time.After(promptTimeout):
		t.Error("canceled attempt did not return while token HTTP was still blocked")
	}
	assert.NoError(t, tokenCtx.Err())
	assert.Equal(t, int32(1), exchanges.Load())
	assert.Zero(t, inferences.Load())
	unblock()
	if !returned {
		select {
		case err := <-done[canceled]:
			assert.ErrorIs(t, err, context.Canceled)
		case <-time.After(testTimeout):
			require.FailNow(t, "canceled attempt did not finish even after token release")
		}
	}
	select {
	case err := <-done[1-canceled]:
		require.NoError(t, err)
	case <-time.After(testTimeout):
		require.FailNow(t, "live attempt did not finish after token release")
	}
	generateHello(t, m)
	assert.Equal(t, int32(1), exchanges.Load())
	assert.Equal(t, int32(2), inferences.Load(), "canceled attempt must not enter the inference transport")
	fake.mu.Lock()
	defer fake.mu.Unlock()
	require.Len(t, fake.tokens, 1)
	assert.Empty(t, fake.tokens[0].headers.Get("Authorization"))
	require.Len(t, fake.requests, 2)
	assert.Equal(t, []string{"follower", "leader"}[canceled], fake.requests[0].headers.Get("X-Test-Attempt"))
	assert.Equal(t, "Bearer vertex-token", fake.requests[0].headers.Get("Authorization"))
}

func TestVertexCredentialWait_WarmStream(t *testing.T) {
	const testTimeout = 3 * time.Second
	fake := &fakeVertex{}
	entered := make(chan struct{})
	headersReady := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(headersReady) })
	defer unblock()
	bodyClosed := make(chan struct{})
	var body *startupBody
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(r.URL.Path, ":streamRawPredict") {
			return fake.RoundTrip(r)
		}
		defer func() { _ = r.Body.Close() }()
		assert.Equal(t, "Bearer vertex-token", r.Header.Get("Authorization"))
		assert.Equal(t, "https://us-east5-aiplatform.googleapis.com/v1/projects/configured-project/locations/us-east5/publishers/anthropic/models/claude-sonnet-4-5@20250929:streamRawPredict", r.URL.String())
		close(entered)
		select {
		case <-headersReady:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
		body = &startupBody{closed: bodyClosed, ReadCloser: io.NopCloser(io.MultiReader(
			strings.NewReader(transportSSE(transportEvents[:3])),
			vertexTestReader(func([]byte) (int, error) {
				<-r.Context().Done()
				return 0, r.Context().Err()
			}),
		))}
		res := transportResponse(r, true)
		_ = res.Body.Close()
		res.Body = body
		return res, nil
	})}
	m := newVertexForTokenTest(t, t.Context(), false, serviceAccountKey(t, nil), client)
	generateHello(t, m)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	type outcome struct {
		result *provider.StreamResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := m.DoStream(ctx, helloCall())
		done <- outcome{res, err}
	}()
	select {
	case <-entered:
	case <-time.After(testTimeout):
		require.FailNow(t, "warming did not provide a model token")
	}
	assert.Empty(t, done, "stream must not return before inference headers")
	unblock()
	var result *provider.StreamResult
	select {
	case out := <-done:
		require.NoError(t, out.err)
		result = out.result
	case <-time.After(testTimeout):
		require.FailNow(t, "stream did not complete preflight")
	}
	cancel()
	select {
	case <-bodyClosed:
	case <-time.After(testTimeout):
		require.FailNow(t, "cancel did not close the inference body")
	}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		for range result.Stream {
		}
	}()
	select {
	case <-drained:
	case <-time.After(testTimeout):
		require.FailNow(t, "stream did not close")
	}
	assert.Equal(t, int32(1), body.closes.Load())
	assert.Len(t, fake.tokens, 1)
}

func TestVertexCredentialWait_ExpiryAndError(t *testing.T) {
	var exchanges atomic.Int32
	fake := &fakeVertex{}
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != fakeTokenURL {
			return fake.RoundTrip(r)
		}
		defer func() { _ = r.Body.Close() }()
		switch exchanges.Add(1) {
		case 1:
			res := jsonResponse(r, `{"error":"invalid_grant"}`)
			res.StatusCode = http.StatusUnauthorized
			return res, nil
		case 2:
			return jsonResponse(r, `{"access_token":"short","expires_in":1}`), nil
		default:
			return jsonResponse(r, `{"access_token":"warm","expires_in":3600}`), nil
		}
	})}
	m := newVertexForTokenTest(t, t.Context(), false, serviceAccountKey(t, nil), client)
	_, err := m.DoGenerate(t.Context(), helloCall())
	assert.ErrorIs(t, err, ErrVertexTokenSource)
	var tokenErr *oauth2.RetrieveError
	require.ErrorAs(t, err, &tokenErr)
	assert.Equal(t, http.StatusUnauthorized, tokenErr.Response.StatusCode)
	assert.JSONEq(t, `{"error":"invalid_grant"}`, string(tokenErr.Body))
	assert.Empty(t, fake.requests)
	for range 3 {
		generateHello(t, m)
	}
	assert.Equal(t, int32(3), exchanges.Load())
	require.Len(t, fake.requests, 3)
	for i, want := range []string{"Bearer short", "Bearer warm", "Bearer warm"} {
		assert.Equal(t, want, fake.requests[i].headers.Get("Authorization"))
	}
}

func TestVertexCredentialWait_Isolation(t *testing.T) {
	const testTimeout = 3 * time.Second
	keyA := serviceAccountKey(t, nil)
	keyB := serviceAccountKey(t, map[string]string{"client_email": "another@example.test"})
	adcKey := serviceAccountKey(t, map[string]string{"client_email": "deployment@example.test"})
	setVertexADCFile(t, adcKey)
	fixtures := []struct {
		token, project, modelID, issuer string
		key                             []byte
	}{
		{"first", "shared", "claude-sonnet-4-5", fakeVertexEmail, keyA},
		{"second", "shared", "claude-sonnet-4-5", "another@example.test", keyB},
		{"same-account-other-model", "shared", "claude-haiku-4-5", fakeVertexEmail, keyA},
		{"deployment", "shared", "claude-sonnet-4-5", "deployment@example.test", nil},
	}
	type exchange struct {
		index int
		req   fakeVertexRequest
	}
	started := make(chan exchange, len(fixtures))
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	models := make([]provider.LanguageModel, len(fixtures))
	errs := make(chan error, len(fixtures))
	exchanges := make([]atomic.Int32, len(fixtures))
	for i, tc := range fixtures {
		client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
			defer func() { _ = r.Body.Close() }()
			if r.URL.String() == fakeTokenURL {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					return nil, err
				}
				if exchanges[i].Add(1) == 1 {
					started <- exchange{i, fakeVertexRequest{url: r.URL.String(), headers: r.Header.Clone(), body: string(body)}}
				}
				select {
				case <-release:
				case <-r.Context().Done():
					return nil, r.Context().Err()
				}
				return jsonResponse(r, fmt.Sprintf(`{"access_token":%q, "expires_in":3600}`, tc.token)), nil
			}
			assert.Equal(t, "https://aiplatform.googleapis.com/v1/projects/"+tc.project+"/locations/global/publishers/anthropic/models/"+ResolveVertexModelID(tc.modelID)+":rawPredict", r.URL.String())
			assert.Equal(t, "Bearer "+tc.token, r.Header.Get("Authorization"))
			return transportResponse(r, false), nil
		})}
		opts := []Option{WithHTTPClient(client), WithRequestOptions(option.WithMaxRetries(0))}
		var err error
		if tc.key == nil {
			models[i], err = NewVertex(t.Context(), "global", tc.project, tc.modelID, opts...)
		} else {
			models[i], err = NewVertexWithCredentials(t.Context(), "global", tc.project, tc.modelID, tc.key, opts...)
		}
		require.NoError(t, err)
		m := models[i]
		go func() {
			_, err := m.DoGenerate(t.Context(), helloCall())
			errs <- err
		}()
	}
	seen := make(map[int]bool)
	for range fixtures {
		select {
		case event := <-started:
			assert.False(t, seen[event.index])
			seen[event.index] = true
			assertVertexTokenRequest(t, event.req, fixtures[event.index].issuer, fakeTokenURL)
			assert.Empty(t, event.req.headers.Get("Authorization"))
		case <-time.After(testTimeout):
			require.FailNow(t, "each constructed model must have its own cold flight")
		}
	}
	unblock()
	for i, m := range models {
		select {
		case err := <-errs:
			require.NoError(t, err)
		case <-time.After(testTimeout):
			require.FailNow(t, "isolated model call did not finish")
		}
		generateHello(t, m)
		assert.Equal(t, int32(1), exchanges[i].Load())
	}
}

func TestVertexCredentialWait_SourcePanic(t *testing.T) {
	key := serviceAccountKey(t, nil)
	synctest.Test(t, func(t *testing.T) {
		const panicPayload = "sensitive token transport panic"
		started := make(chan struct{})
		release := make(chan struct{})
		fake := &fakeVertex{}
		var exchanges atomic.Int32
		client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() == fakeTokenURL && exchanges.Add(1) == 1 {
				_ = r.Body.Close()
				close(started)
				<-release
				panic(panicPayload)
			}
			return fake.RoundTrip(r)
		})}
		m := newVertexForTokenTest(t, t.Context(), false, key, client)
		done := make(chan error, 2)
		call := func() {
			_, err := m.DoGenerate(t.Context(), helloCall())
			done <- err
		}
		go call()
		<-started
		go call()
		synctest.Wait()
		close(release)
		for range 2 {
			err := <-done
			require.ErrorIs(t, err, errVertexTokenPanic)
			assert.ErrorIs(t, err, ErrVertexTokenSource)
			assert.NotContains(t, err.Error(), panicPayload)
		}
		assert.Equal(t, int32(1), exchanges.Load())
		assert.Empty(t, fake.requests)
		generateHello(t, m)
		assert.Equal(t, int32(2), exchanges.Load())
		assert.Len(t, fake.requests, 1)
	})
}

func TestNewVertex_WithHTTPClientWrapsDiscoveryError(t *testing.T) {
	cause := &oauth2.RetrieveError{ErrorCode: "synthetic_discovery_error"}
	original := vertexFindDefaultCredentials
	t.Cleanup(func() { vertexFindDefaultCredentials = original })
	vertexFindDefaultCredentials = func(context.Context, ...string) (*google.Credentials, error) {
		return nil, cause
	}
	client := &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) {
		t.Error("failed credential discovery must not send HTTP requests")
		return nil, cause
	})}
	m, err := NewVertex(t.Context(), "us-east5", "configured-project", "claude-sonnet-4-5", WithHTTPClient(client))
	assert.Nil(t, m)
	require.EqualError(t, err, "anthropic vertex auth: failed to find default credentials: "+cause.Error())
	assert.ErrorIs(t, err, cause)
	var got *oauth2.RetrieveError
	if assert.ErrorAs(t, err, &got) {
		assert.Same(t, cause, got)
	}
	assert.NotErrorIs(t, err, ErrVertexTokenSource)
}

func TestNewVertex_WithHTTPClientContainsDiscoveryPanic(t *testing.T) {
	const panicPayload = "sensitive credential discovery panic"
	original := vertexFindDefaultCredentials
	t.Cleanup(func() { vertexFindDefaultCredentials = original })
	vertexFindDefaultCredentials = func(_ context.Context, scopes ...string) (*google.Credentials, error) {
		assert.Equal(t, []string{vertexCloudPlatformScope}, scopes)
		panic(panicPayload)
	}
	m, err := NewVertex(t.Context(), "us-east5", "configured-project", "claude-sonnet-4-5", WithHTTPClient(&http.Client{}))
	require.ErrorContains(t, err, "credential discovery panicked")
	assert.NotErrorIs(t, err, ErrVertexTokenSource)
	assert.NotContains(t, err.Error(), panicPayload)
	assert.Nil(t, m)
}

type vertexTokenSourceFunc func() (*oauth2.Token, error)

func (f vertexTokenSourceFunc) Token() (*oauth2.Token, error) { return f() }

func TestVertexCredentialWait_ExchangeHTTPDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wait := newVertexCredentialWait(t.Context())
		wait.timeout = time.Second
		bodyClosed := make(chan struct{})
		m := &model{httpClient: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
			assert.Empty(t, r.Header.Get("Authorization"))
			res := jsonResponse(r, "")
			res.Body = &startupBody{closed: bodyClosed, ReadCloser: io.NopCloser(vertexTestReader(func([]byte) (int, error) {
				<-r.Context().Done()
				return 0, r.Context().Err()
			}))}
			return res, nil
		})}}
		client, _ := m.oauthContext(t.Context(), wait).Value(oauth2.HTTPClient).(*http.Client)
		wait.source = vertexTokenSourceFunc(func() (*oauth2.Token, error) {
			resp, err := client.Get(fakeTokenURL)
			if err != nil {
				return nil, err
			}
			defer func() { _ = resp.Body.Close() }()
			_, err = io.ReadAll(resp.Body)
			return nil, err
		})
		_, err := wait.token(t.Context())
		require.ErrorIs(t, err, context.DeadlineExceeded)
		synctest.Wait()
		select {
		case <-bodyClosed:
		default:
			t.Error("exchange deadline did not stop and close the token response body")
		}
	})
}

func TestVertexCredentialWait_TimedOutSourceOccupiesSlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := make(chan struct{})
		release := make(chan struct{})
		unblock := sync.OnceFunc(func() { close(release) })
		defer unblock()
		var exchanges atomic.Int32
		wait := &vertexCredentialWait{lifetime: t.Context(), timeout: time.Second, source: vertexTokenSourceFunc(func() (*oauth2.Token, error) {
			if exchanges.Add(1) == 1 {
				close(started)
				<-release
			}
			return &oauth2.Token{AccessToken: "token"}, nil
		})}
		done := make(chan error, 1)
		go func() {
			_, err := wait.token(t.Context())
			done <- err
		}()
		<-started
		require.ErrorIs(t, <-done, context.DeadlineExceeded)
		for range 10 {
			_, err := wait.token(t.Context())
			require.ErrorIs(t, err, context.DeadlineExceeded)
		}
		assert.Equal(t, int32(1), exchanges.Load())
		unblock()
		synctest.Wait()
		token, err := wait.token(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "token", token.AccessToken)
		assert.Equal(t, int32(2), exchanges.Load())
	})
}
