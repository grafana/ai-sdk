package chatcompletions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type deadlineResponseWriter struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
	err       error
}

func (w *deadlineResponseWriter) SetWriteDeadline(deadline time.Time) error {
	w.deadlines = append(w.deadlines, deadline)
	return w.err
}

type slowResponseWriter struct {
	*httptest.ResponseRecorder
	flushing chan struct{}
	release  chan struct{}
}

func (w *slowResponseWriter) Flush() {
	if !w.Flushed {
		close(w.flushing)
		<-w.release
	}
	w.ResponseRecorder.Flush()
}

func TestStreamWriter_BudgetCancelsProviderWhileFlushIsBlocked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		modelStopped := make(chan error, 1)
		model := &fakeModel{stream: func(ctx context.Context, _ provider.CallOptions) (*provider.StreamResult, error) {
			parts := make(chan provider.StreamPart)
			go func() {
				<-ctx.Done()
				modelStopped <- ctx.Err()
				close(parts)
			}()
			return &provider.StreamResult{Stream: parts}, nil
		}}
		runtime, err := execution.New(execution.Config{
			Selector: func(_ context.Context, id string, _ provider.CallOptions, _ json.RawMessage) (execution.Selection, error) {
				return execution.Selection{ID: id, Model: model}, nil
			},
			Limits: execution.DefaultLimits, RequestBudget: time.Second,
		})
		require.NoError(t, err)
		h, err := New(runtime)
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, Path, strings.NewReader(strings.TrimSuffix(basic, "}")+`,"stream":true}`))
		req.Header.Set("Content-Type", "application/json")
		writer := &slowResponseWriter{ResponseRecorder: httptest.NewRecorder(), flushing: make(chan struct{}), release: make(chan struct{})}
		done := make(chan struct{})
		go func() {
			defer close(done)
			h.ServeHTTP(writer, req)
		}()
		<-writer.flushing
		err = <-modelStopped
		close(writer.release)
		<-done
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Equal(t, http.StatusOK, writer.Code)
		assert.Contains(t, writer.Body.String(), `"code":"timeout"`)
		assert.NotContains(t, writer.Body.String(), "[DONE]")
	})
}

func TestStreamWriter_RequestDeadline(t *testing.T) {
	for _, tc := range []struct {
		name     string
		deadline bool
		err      error
		status   int
	}{
		{name: "preserve host deadline when request has none", status: 200},
		{name: "apply request deadline", deadline: true, status: 200},
		{name: "plugin writer need not support deadlines", deadline: true, err: http.ErrNotSupported, status: 200},
		{name: "real writer failure", deadline: true, err: errors.New("write deadline failed"), status: 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := testHandler(t, &fakeModel{stream: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				return partsStream(textParts()...), nil
			}})
			req := httptest.NewRequest(http.MethodPost, Path, strings.NewReader(strings.TrimSuffix(basic, "}")+`,"stream":true}`))
			req.Header.Set("Content-Type", "application/json")
			deadline := time.Now().Add(time.Minute)
			if tc.deadline {
				ctx, cancel := context.WithDeadline(req.Context(), deadline)
				defer cancel()
				req = req.WithContext(ctx)
			}
			writer := &deadlineResponseWriter{ResponseRecorder: httptest.NewRecorder(), err: tc.err}
			h.ServeHTTP(writer, req)
			assert.Equal(t, tc.status, writer.Code)
			if tc.deadline {
				require.Equal(t, []time.Time{deadline}, writer.deadlines)
			} else {
				assert.Empty(t, writer.deadlines)
			}
			if tc.status == 200 {
				assert.Contains(t, writer.Body.String(), "[DONE]")
			} else {
				assert.NotContains(t, writer.Body.String(), "[DONE]")
			}
		})
	}
}
