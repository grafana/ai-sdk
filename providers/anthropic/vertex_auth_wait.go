package anthropic

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/grafana/ai-sdk/internal/streamrecover"
	"golang.org/x/oauth2"
)

const vertexTokenExchangeTimeout = 30 * time.Second

// ErrVertexTokenSource marks a failure obtaining a token for an explicit-key
// model or an ADC model with WithHTTPClient, while the call and model are live.
// Use errors.Is to match it. The original error is retained for trusted
// diagnostics and may contain credential-provider details.
var ErrVertexTokenSource = errors.New("anthropic vertex auth: token source failed")

var errVertexTokenPanic = errors.New("anthropic vertex auth: token source panicked")

type vertexCredentialWait struct {
	lifetime context.Context
	timeout  time.Duration
	source   oauth2.TokenSource

	mu     sync.Mutex
	cached *oauth2.Token
	flight *vertexTokenFlight
}

type vertexTokenFlight struct {
	ctx   context.Context
	done  chan struct{}
	token *oauth2.Token
	err   error
}

func newVertexCredentialWait(ctx context.Context) *vertexCredentialWait {
	return &vertexCredentialWait{lifetime: ctx, timeout: vertexTokenExchangeTimeout}
}

func (w *vertexCredentialWait) exchangeContext() context.Context {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.flight != nil {
		return w.flight.ctx
	}
	return w.lifetime
}

func (w *vertexCredentialWait) token(ctx context.Context) (*oauth2.Token, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := w.lifetime.Err(); err != nil {
		return nil, err
	}
	w.mu.Lock()
	if tok := w.cached; tok.Valid() {
		w.mu.Unlock()
		return tok, nil
	}
	if w.flight == nil {
		flightCtx, cancel := context.WithTimeout(w.lifetime, w.timeout)
		w.flight = &vertexTokenFlight{ctx: flightCtx, done: make(chan struct{})}
		go w.refresh(w.flight, cancel)
	}
	flight := w.flight
	w.mu.Unlock()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-flight.ctx.Done():
	case <-flight.done:
	}
	select {
	case <-flight.done:
		return flight.token, flight.err
	default:
		return nil, flight.ctx.Err()
	}
}

func (w *vertexCredentialWait) refresh(flight *vertexTokenFlight, cancel context.CancelFunc) {
	defer cancel()
	tok, err := vertexSourceToken(w.source)
	w.mu.Lock()
	defer w.mu.Unlock()
	if ctxErr := vertexContextErr(flight.ctx); ctxErr != nil {
		tok, err = nil, ctxErr
	}
	if err == nil {
		w.cached = tok
	}
	flight.token, flight.err = tok, err
	w.flight = nil
	close(flight.done)
}

func vertexSourceToken(source oauth2.TokenSource) (tok *oauth2.Token, err error) {
	defer streamrecover.Recover(func() { err = errVertexTokenPanic })
	return source.Token()
}

func vertexContextErr(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}

type vertexModelTransport struct {
	base http.RoundTripper
	wait *vertexCredentialWait
}

func (t vertexModelTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	ctx := r.Context()
	tok, tokenErr := t.wait.token(ctx)
	err := vertexContextErr(ctx)
	if err == nil {
		err = vertexContextErr(t.wait.lifetime)
	}
	if err == nil && tokenErr != nil {
		err = fmt.Errorf("%w: %w", ErrVertexTokenSource, tokenErr)
	}
	if err != nil {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		return nil, err
	}
	r = r.Clone(r.Context())
	tok.SetAuthHeader(r)
	return t.base.RoundTrip(r)
}
