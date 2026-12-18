package nativemodel

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type bedrockRoundTripFunc func(*http.Request) (*http.Response, error)

func (f bedrockRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func isolateBedrockTestAWS(t *testing.T) {
	t.Helper()
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "AWS_") {
			t.Setenv(key, "")
		}
	}
	dir := t.TempDir()
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "credentials"))
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
}

func TestNewBedrock_SignsConfiguredRegionAndEncodedProfile(t *testing.T) {
	isolateBedrockTestAWS(t)
	t.Setenv("AWS_ACCESS_KEY_ID", "DUMMYACCESS")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "dummy-secret")
	t.Setenv("AWS_SESSION_TOKEN", "dummy-session")
	t.Setenv("AWS_BEARER_TOKEN_BEDROCK", "dummy-bearer")
	t.Setenv("AWS_REGION", "us-west-2")
	t.Setenv("AWS_ENDPOINT_URL", "https://wrong.invalid")
	t.Setenv("AWS_ENDPOINT_URL_BEDROCK_RUNTIME", "https://wrong.invalid")
	for _, tc := range []struct{ region, suffix string }{
		{"us-east-2", "amazonaws.com"},
		{"cn-north-1", "amazonaws.com.cn"},
		{"eusc-de-east-1", "amazonaws.eu"},
	} {
		t.Run(tc.region, func(t *testing.T) {
			const profile = "arn:aws:bedrock:us-east-2:123456789012:application-inference-profile/test"
			const escaped = "/model/arn%3Aaws%3Abedrock%3Aus-east-2%3A123456789012%3Aapplication-inference-profile%2Ftest"
			var operations []string
			client := &http.Client{Transport: bedrockRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				assert.Equal(t, "bedrock-runtime."+tc.region+"."+tc.suffix, req.URL.Host)
				assert.Contains(t, req.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=DUMMYACCESS/")
				assert.Contains(t, req.Header.Get("Authorization"), "/"+tc.region+"/bedrock/aws4_request")
				assert.Equal(t, "dummy-session", req.Header.Get("X-Amz-Security-Token"))
				operations = append(operations, strings.TrimPrefix(req.URL.EscapedPath(), escaped))
				body, err := io.ReadAll(req.Body)
				if err != nil {
					return nil, err
				}
				assert.Contains(t, string(body), `"text":"hello"`)
				_ = req.Body.Close()
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"output":{"message":{"role":"assistant","content":[{"text":"world"}]}},"stopReason":"end_turn","usage":{"inputTokens":1,"outputTokens":1,"totalTokens":2}}`)),
				}, nil
			})}
			model := NewBedrock(tc.region, profile, client, NewBedrockWorkload(tc.region))
			options := provider.CallOptions{Prompt: []provider.Message{provider.UserText("hello")}}
			_, err := model.DoGenerate(t.Context(), options)
			require.NoError(t, err)
			stream, err := model.DoStream(t.Context(), options)
			require.NoError(t, err)
			for range stream.Stream {
			}
			assert.Equal(t, []string{"/converse", "/converse-stream"}, operations)
		})
	}
}

func TestBedrockWorkload_CallerCanCancelWhileCredentialSourceIsBlocked(t *testing.T) {
	isolateBedrockTestAWS(t)
	started, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		_, _ = io.WriteString(w, `{"AccessKeyId":"DUMMY","SecretAccessKey":"test-only","Token":"test-session","Expiration":"2099-01-01T00:00:00Z"}`)
	}))
	defer srv.Close()
	defer close(release)
	t.Setenv("AWS_CONTAINER_CREDENTIALS_FULL_URI", srv.URL)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var calls atomic.Int32
	client := &http.Client{Transport: bedrockRoundTripFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, errors.New("inference must not be attempted")
	})}
	model := NewBedrock("us-east-2", "amazon.nova-lite-v1:0", client, NewBedrockWorkload("us-east-2"))
	done := make(chan error, 1)
	go func() {
		_, err := model.DoGenerate(ctx, provider.CallOptions{Prompt: []provider.Message{provider.UserText("hello")}})
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		require.NoError(t, err, "workload retrieval should reach the local source")
		require.FailNow(t, "workload retrieval completed before the local source released")
	case <-time.After(3 * time.Second):
		require.FailNow(t, "workload retrieval did not reach the local source")
	}
	cancel()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(3 * time.Second):
		require.FailNow(t, "canceled caller remained blocked in credential retrieval")
	}
	assert.Zero(t, calls.Load())
}

func TestBedrockWorkload_ConcurrentCanceledInitializationDoesNotPoisonOtherCalls(t *testing.T) {
	firstStarted := make(chan struct{})
	firstDone := make(chan error, 1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var loads atomic.Int32
	want := aws.Credentials{AccessKeyID: "fake-only", SecretAccessKey: "fake-secret"}
	chain := &bedrockWorkload{load: func(ctx context.Context) (aws.CredentialsProvider, error) {
		if loads.Add(1) == 1 {
			close(firstStarted)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) { return want, nil }), nil
	}}
	go func() {
		_, err := chain.Retrieve(ctx)
		firstDone <- err
	}()
	<-firstStarted
	got, err := chain.Retrieve(t.Context())
	require.NoError(t, err)
	assert.Equal(t, want, got)
	cancel()
	require.ErrorIs(t, <-firstDone, context.Canceled)
	got, err = chain.Retrieve(t.Context())
	require.NoError(t, err)
	assert.Equal(t, want, got)
	assert.EqualValues(t, 2, loads.Load())
}

func TestBedrockWorkload_DoesNotCacheCanceledOrFailedInitialization(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var loads int
	want := aws.Credentials{AccessKeyID: "dummy", SecretAccessKey: "test"}
	chain := &bedrockWorkload{load: func(context.Context) (aws.CredentialsProvider, error) {
		loads++
		switch loads {
		case 1:
			cancel()
			return nil, errors.New("private-cancel")
		case 2:
			return nil, errors.New("private-source")
		default:
			return aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) { return want, nil }), nil
		}
	}}
	assert.Zero(t, loads)
	_, err := chain.Retrieve(ctx)
	require.ErrorIs(t, err, context.Canceled)
	_, err = chain.Retrieve(t.Context())
	require.ErrorIs(t, err, errWorkloadCredentials)
	assert.NotContains(t, err.Error(), "private-source")
	for range 2 {
		got, err := chain.Retrieve(t.Context())
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
	assert.Equal(t, 3, loads)
}
