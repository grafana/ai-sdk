package anthropic

import (
	"context"
	"io"
	"net/http"

	"golang.org/x/oauth2"
)

func (m *model) oauthContext(ctx context.Context, wait *vertexCredentialWait) context.Context {
	base := m.httpClient
	if base == nil {
		base, _ = ctx.Value(oauth2.HTTPClient).(*http.Client)
		if base == nil {
			base = http.DefaultClient
		}
	}
	client := *base
	transport := base.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	client.Transport = vertexTokenTransport{base: transport, lifetime: ctx, wait: wait}
	return context.WithValue(ctx, oauth2.HTTPClient, &client)
}

type vertexTokenTransport struct {
	base     http.RoundTripper
	lifetime context.Context
	wait     *vertexCredentialWait
}

func (t vertexTokenTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	lifetime := t.lifetime
	if t.wait != nil {
		lifetime = t.wait.exchangeContext()
	}
	if err := lifetime.Err(); err != nil {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		return nil, err
	}
	deadline, hasDeadline := lifetime.Deadline()
	var ctx context.Context
	var cancel context.CancelFunc
	if hasDeadline {
		ctx, cancel = context.WithDeadline(r.Context(), deadline)
	} else {
		ctx, cancel = context.WithCancel(r.Context())
	}
	stop := context.AfterFunc(lifetime, func() {
		if !hasDeadline || lifetime.Err() != context.DeadlineExceeded {
			cancel()
		}
	})
	finish := func() {
		stop()
		cancel()
	}
	resp, err := t.base.RoundTrip(r.WithContext(ctx))
	if err != nil || resp == nil || resp.Body == nil {
		finish()
		return resp, err
	}
	resp.Body = vertexTokenBody{ReadCloser: resp.Body, finish: finish}
	return resp, nil
}

type vertexTokenBody struct {
	io.ReadCloser
	finish func()
}

func (b vertexTokenBody) Close() error {
	defer b.finish()
	return b.ReadCloser.Close()
}
