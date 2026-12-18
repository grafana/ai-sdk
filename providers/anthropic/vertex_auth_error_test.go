package anthropic

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/grafana/ai-sdk/fallback"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

func TestVertexCredentialError_Classification(t *testing.T) {
	const diagnostic = "synthetic provider diagnostic"
	opaque := errors.New(diagnostic)
	key := serviceAccountKey(t, nil)
	for _, streaming := range []bool{false, true} {
		for _, tc := range []struct {
			name   string
			want   error
			marked bool
			status int
			fetch  func(context.CancelFunc, context.CancelFunc) (*oauth2.Token, error)
		}{
			{name: "opaque ADC", want: opaque, marked: true, fetch: func(_, _ context.CancelFunc) (*oauth2.Token, error) {
				return nil, fmt.Errorf("ADC: %w", opaque)
			}},
			{name: "source deadline", want: context.DeadlineExceeded, marked: true, fetch: func(_, _ context.CancelFunc) (*oauth2.Token, error) {
				return nil, fmt.Errorf("ADC: %w", context.DeadlineExceeded)
			}},
			{name: "caller cancellation wins", want: context.Canceled, fetch: func(cancelCall, _ context.CancelFunc) (*oauth2.Token, error) {
				cancelCall()
				return nil, opaque
			}},
			{name: "constructor cancellation wins", want: context.Canceled, fetch: func(_, cancelModel context.CancelFunc) (*oauth2.Token, error) {
				cancelModel()
				return nil, opaque
			}},
			{name: "native 401", status: http.StatusUnauthorized},
			{name: "native 403", status: http.StatusForbidden},
		} {
			t.Run(fmt.Sprintf("stream=%t/%s", streaming, tc.name), func(t *testing.T) {
				ctx, cancelCall := context.WithCancel(t.Context())
				defer cancelCall()
				lifetime, cancelModel := context.WithCancel(t.Context())
				defer cancelModel()
				fake := &fakeVertex{}
				client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
					if r.URL.String() == fakeTokenURL {
						return fake.RoundTrip(r)
					}
					defer func() { _ = r.Body.Close() }()
					assert.NotZero(t, tc.status, "source failure must not reach inference")
					res := jsonResponse(r, `{"type":"error","error":{"type":"permission_error","message":"`+diagnostic+`"}}`)
					res.StatusCode = tc.status
					return res, nil
				})}
				var m provider.LanguageModel
				if tc.fetch == nil {
					m = newVertexForTokenTest(t, lifetime, false, key, client)
				} else {
					original := vertexFindDefaultCredentials
					t.Cleanup(func() { vertexFindDefaultCredentials = original })
					vertexFindDefaultCredentials = func(context.Context, ...string) (*google.Credentials, error) {
						return &google.Credentials{TokenSource: vertexTokenSourceFunc(func() (*oauth2.Token, error) {
							return tc.fetch(cancelCall, cancelModel)
						})}, nil
					}
					var err error
					m, err = NewVertex(lifetime, "us-east5", "configured-project", "claude-sonnet-4-5", WithHTTPClient(client), WithRequestOptions(option.WithMaxRetries(0)))
					require.NoError(t, err)
				}
				err := callVertexForError(ctx, m, streaming)
				require.Error(t, err)
				assert.Equal(t, tc.marked, errors.Is(err, ErrVertexTokenSource))
				var apiErr *provider.APICallError
				if tc.status == 0 {
					assert.ErrorIs(t, err, tc.want)
					assert.False(t, errors.As(err, &apiErr))
					assert.Equal(t, tc.want == opaque, errors.Is(err, opaque))
					assert.True(t, fallback.DefaultDecider(err))
				} else {
					require.ErrorAs(t, err, &apiErr)
					assert.Equal(t, tc.status, apiErr.StatusCode)
					assert.Contains(t, apiErr.ResponseBody, diagnostic)
					assert.False(t, fallback.DefaultDecider(err))
				}
			})
		}
	}
}

func TestVertexCredentialError_ElapsedDeadline(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		for _, duringModelLifetime := range []bool{false, true} {
			t.Run(fmt.Sprintf("stream=%t/model_deadline=%t", streaming, duringModelLifetime), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					const waitTime = time.Second
					lifetime := t.Context()
					if duringModelLifetime {
						lifetime = vertexDeadlineBeforeNotification{lifetime, time.Now().Add(waitTime)}
					}
					wait := newVertexCredentialWait(lifetime)
					wait.timeout = 2 * waitTime
					if !duringModelLifetime {
						wait.timeout = waitTime
					}
					creds := &google.Credentials{TokenSource: vertexTokenSourceFunc(func() (*oauth2.Token, error) {
						time.Sleep(waitTime)
						return nil, errors.New("source returned before deadline notification")
					})}
					client := &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) {
						t.Error("timed-out token flight must not send inference")
						return nil, errors.New("unexpected inference")
					})}
					m := newVertexModel("claude-sonnet-4-5", []Option{WithHTTPClient(client), WithRequestOptions(option.WithMaxRetries(0))})
					err := m.configureVertexClient(lifetime, "us-east5", "configured-project", creds, wait, "")
					require.NoError(t, err)
					err = callVertexForError(t.Context(), m, streaming)
					assert.Equal(t, !duringModelLifetime, errors.Is(err, ErrVertexTokenSource))
					assert.ErrorIs(t, err, context.DeadlineExceeded)
					assert.NoError(t, lifetime.Err())
				})
			})
		}
	}
}

func TestVertexCredentialError_ShorterTokenHTTPTimeout(t *testing.T) {
	key := serviceAccountKey(t, nil)
	synctest.Test(t, func(t *testing.T) {
		lifetime, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
			defer func() { _ = r.Body.Close() }()
			assert.Equal(t, fakeTokenURL, r.URL.String(), "a token timeout must not send inference")
			ctx, stop := context.WithTimeout(r.Context(), time.Second)
			defer stop()
			<-ctx.Done()
			return nil, ctx.Err()
		})}
		m := newVertexForTokenTest(t, lifetime, false, key, client)
		err := callVertexForError(t.Context(), m, false)
		assert.ErrorIs(t, err, ErrVertexTokenSource)
		assert.ErrorContains(t, err, context.DeadlineExceeded.Error())
		assert.NotErrorIs(t, err, context.Canceled)
		assert.NoError(t, lifetime.Err())
	})
}

type vertexDeadlineBeforeNotification struct {
	context.Context
	deadline time.Time
}

func (c vertexDeadlineBeforeNotification) Deadline() (time.Time, bool) { return c.deadline, true }

func callVertexForError(ctx context.Context, m provider.LanguageModel, streaming bool) error {
	if streaming {
		_, err := m.DoStream(ctx, helloCall())
		return err
	}
	_, err := m.DoGenerate(ctx, helloCall())
	return err
}
