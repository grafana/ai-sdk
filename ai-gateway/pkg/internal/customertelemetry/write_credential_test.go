package customertelemetry

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewWriteCredential(t *testing.T) {
	const canary = "synthetic-write-token"
	for _, tc := range []struct {
		name, body string
		want       error
	}{
		{name: "one line", body: canary},
		{name: "LF", body: canary + "\n"},
		{name: "CRLF", body: canary + "\r\n"},
		{name: "empty", want: ErrWriteCredentialInvalid},
		{name: "blank", body: "\n", want: ErrWriteCredentialInvalid},
		{name: "surrounding space", body: " " + canary, want: ErrWriteCredentialInvalid},
		{name: "multiple lines", body: canary + "\n\n", want: ErrWriteCredentialInvalid},
		{name: "control byte", body: canary + "\x00", want: ErrWriteCredentialInvalid},
		{name: "oversized", body: strings.Repeat(canary, maxWriteCredentialBytes/len(canary)+1), want: ErrWriteCredentialInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NewWriteCredential(tc.body)
			if tc.want != nil {
				require.ErrorIs(t, err, tc.want)
				assert.NotContains(t, err.Error(), canary)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, canary, got.token)
			assert.NotContains(t, got.version, canary)
		})
	}
}

func TestWriteCredential_ProcessSnapshot(t *testing.T) {
	old, err := NewWriteCredential("fake-v1")
	require.NoError(t, err)
	next, err := NewWriteCredential("fake-v2")
	require.NoError(t, err)
	stack := testStack(t, "stacks-101")
	traceRef, ok, err := old.Reference(t.Context(), stack, SignalTraces)
	require.NoError(t, err)
	require.True(t, ok)
	metricRef, ok, err := old.Reference(t.Context(), stack, SignalMetrics)
	require.NoError(t, err)
	require.True(t, ok)
	assert.NotEqual(t, traceRef.Name, metricRef.Name)
	assert.Equal(t, traceRef.Version, metricRef.Version)
	assert.NotEqual(t, traceRef.Version, next.reference(SignalTraces).Version)
	assert.Equal(t, "fake-v1", old.token)
	assert.Equal(t, "fake-v2", next.token)
	genRef, ok, err := old.Reference(t.Context(), stack, SignalGenerations)
	require.NoError(t, err)
	require.True(t, ok)
	assert.NotEqual(t, traceRef.Name, genRef.Name)
	_, ok, err = next.Reference(t.Context(), stack, SignalLogs)
	require.NoError(t, err)
	assert.False(t, ok)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err = next.Reference(ctx, stack, SignalTraces)
	assert.ErrorIs(t, err, context.Canceled)
}
