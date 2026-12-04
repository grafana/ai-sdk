package anthropic

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type vertexTestReader func([]byte) (int, error)

func (read vertexTestReader) Read(p []byte) (int, error) { return read(p) }

func TestVertexTokenExchange_Lifetime(t *testing.T) {
	const deadline = 500 * time.Millisecond
	const testTimeout = 3 * time.Second
	for _, adc := range []bool{false, true} {
		name := "explicit key"
		if adc {
			name = "file-backed ADC"
		}
		t.Run(name, func(t *testing.T) {
			key := serviceAccountKey(t, nil)
			if adc {
				setVertexADCFile(t, key)
			}
			for _, tc := range []struct {
				name          string
				waitForBody   bool
				modelDeadline time.Duration
				clientTimeout time.Duration
				want          error
			}{
				{name: "lifetime cancels request", want: context.Canceled},
				{name: "lifetime cancels body", waitForBody: true, want: context.Canceled},
				{name: "lifetime deadline", waitForBody: true, modelDeadline: deadline, want: context.DeadlineExceeded},
				{name: "client timeout wins", waitForBody: true, modelDeadline: 5 * testTimeout, clientTimeout: deadline, want: context.DeadlineExceeded},
			} {
				t.Run(tc.name, func(t *testing.T) {
					started := make(chan context.Context, 1)
					release := make(chan struct{})
					defer close(release)
					block := func(ctx context.Context) error {
						started <- ctx
						select {
						case <-ctx.Done():
							return ctx.Err()
						case <-release:
							return errors.New("test released token request")
						}
					}
					rt := transportFunc(func(r *http.Request) (*http.Response, error) {
						_ = r.Body.Close()
						if r.URL.String() != fakeTokenURL {
							return nil, errors.New("unexpected inference request")
						}
						if !tc.waitForBody {
							return nil, block(r.Context())
						}
						res := jsonResponse(r, "")
						res.Body = io.NopCloser(vertexTestReader(func([]byte) (int, error) { return 0, block(r.Context()) }))
						return res, nil
					})
					client := &http.Client{Transport: rt, Timeout: tc.clientTimeout}
					var ctx context.Context
					var cancel context.CancelFunc
					if tc.modelDeadline != 0 {
						ctx, cancel = context.WithTimeout(t.Context(), tc.modelDeadline)
					} else {
						ctx, cancel = context.WithCancel(t.Context())
					}
					defer cancel()
					m := newVertexForTokenTest(t, ctx, adc, key, client)
					done := make(chan error, 1)
					go func() {
						_, err := m.DoGenerate(t.Context(), helloCall())
						done <- err
					}()
					select {
					case tokenCtx := <-started:
						if tc.modelDeadline == 0 {
							cancel()
						} else if want, ok := ctx.Deadline(); ok {
							got, hasDeadline := tokenCtx.Deadline()
							assert.True(t, hasDeadline)
							if tc.clientTimeout == 0 {
								assert.Equal(t, want, got)
							} else {
								assert.True(t, got.Before(want))
							}
						}
					case <-time.After(testTimeout):
						require.FailNow(t, "token exchange did not start")
					}
					select {
					case err := <-done:
						require.ErrorContains(t, err, tc.want.Error())
						if tc.clientTimeout == 0 {
							assert.NotErrorIs(t, err, ErrVertexTokenSource)
						}
					case <-time.After(testTimeout):
						require.FailNow(t, "token exchange did not stop")
					}
				})
			}
		})
	}
}

func newVertexForTokenTest(t *testing.T, ctx context.Context, adc bool, key []byte, client *http.Client) provider.LanguageModel {
	t.Helper()
	opts := []Option{WithHTTPClient(client), WithRequestOptions(option.WithMaxRetries(0))}
	var m provider.LanguageModel
	var err error
	if adc {
		m, err = NewVertex(ctx, "us-east5", "configured-project", "claude-sonnet-4-5", opts...)
	} else {
		m, err = NewVertexWithCredentials(ctx, "us-east5", "configured-project", "claude-sonnet-4-5", key, opts...)
	}
	require.NoError(t, err)
	return m
}

func TestVertexTokenExchange_CheckRedirect(t *testing.T) {
	const destination = "https://oauth2.vertex.test/redirect"
	calls, redirects := 0, 0
	client := &http.Client{
		Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
			_ = r.Body.Close()
			calls++
			res := jsonResponse(r, "")
			res.StatusCode = http.StatusTemporaryRedirect
			res.Header.Set("Location", destination)
			return res, nil
		}),
		CheckRedirect: func(r *http.Request, _ []*http.Request) error {
			redirects++
			assert.Equal(t, destination, r.URL.String())
			return errors.New("test redirect blocked")
		},
	}
	m := newVertexForTokenTest(t, t.Context(), false, serviceAccountKey(t, nil), client)
	_, err := m.DoGenerate(t.Context(), helloCall())
	require.ErrorContains(t, err, "test redirect blocked")
	assert.Equal(t, 1, calls)
	assert.Equal(t, 1, redirects)
}

func TestVertexTokenExchange_IndependentOfFirstCall(t *testing.T) {
	const wait = 3 * time.Second
	started := make(chan context.Context, 1)
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	fake := &fakeVertex{}
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == fakeTokenURL {
			started <- r.Context()
			select {
			case <-release:
			case <-r.Context().Done():
				_ = r.Body.Close()
				return nil, r.Context().Err()
			}
		}
		return fake.RoundTrip(r)
	})}
	m := newVertexForTokenTest(t, t.Context(), false, serviceAccountKey(t, nil), client)
	callCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := m.DoGenerate(callCtx, helloCall())
		done <- err
	}()
	select {
	case tokenCtx := <-started:
		cancel()
		assert.NoError(t, tokenCtx.Err())
	case <-time.After(wait):
		require.FailNow(t, "token exchange did not start")
	}
	unblock()
	select {
	case err := <-done:
		require.ErrorContains(t, err, context.Canceled.Error())
	case <-time.After(wait):
		require.FailNow(t, "first model call did not stop")
	}
	generateHello(t, m)
	assert.Len(t, fake.tokens, 1)
	assert.Len(t, fake.requests, 1)
}
