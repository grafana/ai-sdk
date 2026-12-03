package customertelemetry

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadWriteCredential(t *testing.T) {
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
			path := filepath.Join(t.TempDir(), "token")
			require.NoError(t, os.WriteFile(path, []byte(tc.body), 0o600))
			got, err := LoadWriteCredential(path)
			if tc.want != nil {
				require.ErrorIs(t, err, tc.want)
				assert.NotContains(t, err.Error(), canary)
				assert.NotContains(t, err.Error(), path)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, canary, got.token)
			assert.NotContains(t, got.version, canary)
		})
	}
	dir := t.TempDir()
	for _, path := range []string{dir, filepath.Join(dir, "missing")} {
		_, err := LoadWriteCredential(path)
		require.ErrorIs(t, err, ErrWriteCredentialUnavailable)
		assert.NotContains(t, err.Error(), path)
	}
	t.Run("unreadable", func(t *testing.T) {
		path := filepath.Join(dir, "unreadable")
		require.NoError(t, os.WriteFile(path, []byte(canary), 0o000))
		if os.Geteuid() == 0 {
			t.Skip("root can read permission-restricted files")
		}
		_, err := LoadWriteCredential(path)
		require.ErrorIs(t, err, ErrWriteCredentialUnavailable)
		assert.NotContains(t, err.Error(), canary)
	})
}

func TestWriteCredential_ProcessSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(path, []byte("fake-v1"), 0o600))
	link := filepath.Join(t.TempDir(), "volume-link")
	require.NoError(t, os.Symlink(path, link))
	old, err := LoadWriteCredential(link)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, []byte("fake-v2"), 0o600))
	next, err := LoadWriteCredential(link)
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
