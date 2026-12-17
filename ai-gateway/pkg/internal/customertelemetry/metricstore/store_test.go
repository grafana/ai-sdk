package metricstore

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	_ Store = (*Memory)(nil)
	_ Store = (*MySQL)(nil)
)

func replace(t testing.TB, store Store, key [32]byte, value []byte) {
	t.Helper()
	require.NoError(t, store.Update(t.Context(), key, func([]byte, time.Time) ([]byte, error) {
		return value, nil
	}))
}

func read(t testing.TB, store Store, key [32]byte) []byte {
	t.Helper()
	var got []byte
	require.NoError(t, store.Update(t.Context(), key, func(previous []byte, now time.Time) ([]byte, error) {
		assert.Equal(t, time.UTC, now.Location())
		got = previous
		return nil, nil
	}))
	return got
}

func testStore(t *testing.T, store, peer Store) {
	t.Helper()
	t.Run("value ownership and rollback", func(t *testing.T) {
		key := [32]byte{1}
		assert.Nil(t, read(t, store, key))
		value := []byte{0, 255, 0}
		replace(t, store, key, value)
		value[0]++
		got := read(t, peer, key)
		require.Equal(t, []byte{0, 255, 0}, got)
		got[0]++

		rejected := errors.New("rejected")
		err := store.Update(t.Context(), key, func(previous []byte, _ time.Time) ([]byte, error) {
			previous[0]++
			return previous, rejected
		})
		require.ErrorIs(t, err, rejected)
		assert.Equal(t, []byte{0, 255, 0}, read(t, peer, key))
		assert.Nil(t, read(t, peer, [32]byte{2}))
		replace(t, peer, key, []byte{})
		assert.Equal(t, []byte{}, read(t, store, key))
	})
	t.Run("payload bound", func(t *testing.T) {
		key := [32]byte{3}
		full := bytes.Repeat([]byte{255}, 1<<20)
		replace(t, store, key, full)
		err := peer.Update(t.Context(), key, func([]byte, time.Time) ([]byte, error) {
			return make([]byte, len(full)+1), nil
		})
		require.ErrorIs(t, err, ErrTooLarge)
		assert.True(t, bytes.Equal(full, read(t, store, key)))
	})
	t.Run("cancellation", func(t *testing.T) {
		key := [32]byte{4}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		err := store.Update(ctx, key, func([]byte, time.Time) ([]byte, error) {
			cancel()
			return []byte{1}, nil
		})
		require.ErrorIs(t, err, context.Canceled)
		err = store.Update(ctx, key, func([]byte, time.Time) ([]byte, error) {
			t.Fatal("called after cancellation")
			return nil, nil
		})
		require.ErrorIs(t, err, context.Canceled)
		assert.Nil(t, read(t, peer, key))
	})
	t.Run("concurrent first write and increments", func(t *testing.T) {
		key := [32]byte{5}
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		const workers, iterations = 8, 10
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range workers {
			writer := []Store{store, peer}[i%2]
			wg.Go(func() {
				<-start
				for range iterations {
					err := writer.Update(ctx, key, func(previous []byte, _ time.Time) ([]byte, error) {
						if previous == nil {
							return []byte{1}, nil
						}
						previous[0]++
						return previous, nil
					})
					if !assert.NoError(t, err) {
						return
					}
				}
			})
		}
		close(start)
		wg.Wait()
		assert.Equal(t, []byte{workers * iterations}, read(t, peer, key))
	})
	t.Run("suspend preserves dedup state until a producer wakes the key", func(t *testing.T) {
		key := [32]byte{101}
		replace(t, store, key, []byte{7})
		require.NoError(t, peer.Update(t.Context(), key, func([]byte, time.Time) ([]byte, error) {
			return nil, ErrSuspend
		}))
		keys, err := store.List(t.Context(), nil, 100)
		require.NoError(t, err)
		require.NotContains(t, keys, key)
		require.Equal(t, []byte{7}, read(t, store, key))
		replace(t, store, key, []byte{8})
		keys, err = peer.List(t.Context(), nil, 100)
		require.NoError(t, err)
		require.Contains(t, keys, key)
	})
	t.Run("keyset pages", func(t *testing.T) {
		for _, n := range []byte{241, 242, 243} {
			replace(t, store, [32]byte{n}, []byte{n})
		}
		first, err := peer.List(t.Context(), &[32]byte{240}, 2)
		require.NoError(t, err)
		require.Equal(t, [][32]byte{{241}, {242}}, first)
		last, err := peer.List(t.Context(), &first[1], 2)
		require.NoError(t, err)
		require.Equal(t, [][32]byte{{243}}, last)
	})
}

func TestMemory(t *testing.T) {
	store := NewMemory(8)
	testStore(t, store, store)

	t.Run("capacity and idle expiry", func(t *testing.T) {
		store := NewMemory(1)
		now := time.Now()
		store.now = func() time.Time { return now }
		a, b := [32]byte{1}, [32]byte{2}
		replace(t, store, a, []byte("one"))
		now = now.Add(23 * time.Hour)
		replace(t, store, a, []byte("two"))
		now = now.Add(24*time.Hour - time.Nanosecond)
		for _, s := range []*Memory{NewMemory(0), NewMemory(-1), store} {
			assert.Nil(t, read(t, s, b))
			err := s.Update(t.Context(), b, func([]byte, time.Time) ([]byte, error) {
				return []byte("three"), nil
			})
			require.ErrorIs(t, err, ErrCapacity)
		}
		assert.Equal(t, []byte("two"), read(t, store, a))
		now = now.Add(time.Nanosecond)
		assert.Nil(t, read(t, store, a))
		replace(t, store, b, []byte("three"))
		assert.Len(t, store.records, 1)
		assert.Equal(t, []byte("three"), read(t, store, b))
	})
}
