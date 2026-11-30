package sse

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/require"
)

func TestReader_FramingCorpus(t *testing.T) {
	input, err := os.ReadFile("testdata/framing.json")
	require.NoError(t, err)
	var cases []struct {
		Name, Wire string
		Events     []string
	}
	require.NoError(t, json.Unmarshal(input, &cases))
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			wire := []byte(tc.Wire)
			for split := 0; split <= len(wire); split++ {
				t.Run(fmt.Sprintf("split-%d", split), func(t *testing.T) {
					src := io.MultiReader(bytes.NewReader(wire[:split]), bytes.NewReader(wire[split:]))
					require.Equal(t, tc.Events, collect(t, src))
				})
			}
			t.Run("one-byte-reads", func(t *testing.T) {
				require.Equal(t, tc.Events, collect(t, iotest.OneByteReader(bytes.NewReader(wire))))
			})
		})
	}
}

func TestReader_TransportError(t *testing.T) {
	cause := errors.New("connection closed unexpectedly")
	src := io.MultiReader(bytes.NewBufferString("data: first\r\rdata: partial"), iotest.ErrReader(cause))
	reader := NewReader(src)
	got, err := reader.Next()
	require.NoError(t, err)
	require.Equal(t, "first", string(got))
	got, err = reader.Next()
	require.ErrorIs(t, err, cause)
	require.Nil(t, got)
}

func TestReader_InitialTransportError(t *testing.T) {
	src := strings.NewReader("d")
	reader := NewReader(iotest.DataErrReader(src))
	data, err := reader.Next()
	require.Nil(t, data)
	require.ErrorIs(t, err, io.EOF)

	reader = NewReader(iotest.TimeoutReader(strings.NewReader("d")))
	data, err = reader.Next()
	require.Nil(t, data)
	require.ErrorIs(t, err, iotest.ErrTimeout)
}

func collect(t *testing.T, src io.Reader) []string {
	t.Helper()
	data := []string{}
	reader := NewReader(src)
	for {
		value, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return data
		}
		require.NoError(t, err)
		data = append(data, string(value))
	}
}
