package metricstore

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/customertelemetry/internal/metrictest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestE2EMySQL(t *testing.T) {
	db, dsn := metrictest.MySQL(t)
	peer := metrictest.Open(t, dsn)
	ctx := t.Context()
	store := NewMySQL(db)
	err := store.Update(ctx, [32]byte{}, func([]byte, time.Time) ([]byte, error) {
		t.Fatal("missing table must fail before callback")
		return nil, nil
	})
	require.ErrorContains(t, err, "1146")
	_, err = db.ExecContext(ctx, Schema)
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), PublisherSchema)
	require.NoError(t, err)

	t.Run("missing row rollback", func(t *testing.T) {
		assert.Nil(t, read(t, store, [32]byte{}))
		rejected := errors.New("rejected")
		err := store.Update(ctx, [32]byte{}, func([]byte, time.Time) ([]byte, error) {
			return []byte{1}, rejected
		})
		require.ErrorIs(t, err, rejected)
		var count int
		require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM customer_metric_state").Scan(&count))
		assert.Zero(t, count)
	})
	testStore(t, store, NewMySQL(peer))
	t.Run("database time after lock", func(t *testing.T) {
		key := [32]byte{6}
		replace(t, store, key, []byte{1})
		tx, err := db.BeginTx(ctx, nil)
		require.NoError(t, err)
		defer func() { _ = tx.Rollback() }()
		_, err = tx.ExecContext(ctx, "UPDATE customer_metric_state SET payload = ? WHERE destination = ?", []byte{2}, key[:])
		require.NoError(t, err)
		done := make(chan error, 1)
		var observed time.Time
		go func() {
			done <- NewMySQL(peer).Update(ctx, key, func(previous []byte, now time.Time) ([]byte, error) {
				assert.Equal(t, []byte{2}, previous)
				observed = now
				return nil, nil
			})
		}()
		select {
		case err := <-done:
			t.Fatalf("update returned while row locked: %v", err)
		case <-time.After(100 * time.Millisecond):
		}
		var beforeUnlock int64
		require.NoError(t, tx.QueryRowContext(ctx, "SELECT UNIX_TIMESTAMP(NOW(6)) * 1000000 DIV 1").Scan(&beforeUnlock))
		require.NoError(t, tx.Commit())
		require.NoError(t, <-done)
		assert.GreaterOrEqual(t, observed.UnixMicro(), beforeUnlock)
		assert.WithinDuration(t, time.UnixMicro(beforeUnlock), observed, 10*time.Second)
	})
	t.Run("read keeps the original timestamp", func(t *testing.T) {
		key := [32]byte{10}
		replace(t, store, key, []byte{1})
		_, err := db.ExecContext(ctx, "UPDATE customer_metric_state SET updated_at = UTC_TIMESTAMP(6) - INTERVAL 23 HOUR WHERE destination = ?", key[:])
		require.NoError(t, err)
		timestamp := func() string {
			var stamp string
			require.NoError(t, db.QueryRowContext(ctx, "SELECT updated_at FROM customer_metric_state WHERE destination = ?", key[:]).Scan(&stamp))
			return stamp
		}
		before := timestamp()
		assert.Equal(t, []byte{1}, read(t, store, key))
		assert.Equal(t, before, timestamp())
	})
	t.Run("expiry and bounded prune", func(t *testing.T) {
		a, b, c := [32]byte{7}, [32]byte{8}, [32]byte{9}
		for _, key := range [][32]byte{a, b, c} {
			replace(t, store, key, []byte{1})
		}
		_, err := db.ExecContext(ctx, `UPDATE customer_metric_state SET updated_at = UTC_TIMESTAMP(6) - INTERVAL 25 HOUR
			WHERE destination IN (?, ?, ?)`, a[:], b[:], c[:])
		require.NoError(t, err)
		assert.Nil(t, read(t, store, a))
		err = store.Update(ctx, c, func(previous []byte, _ time.Time) ([]byte, error) {
			assert.Nil(t, previous)
			return []byte{2}, nil
		})
		require.NoError(t, err)
		_, err = store.Prune(ctx, time.Hour, 1)
		require.Error(t, err)
		_, err = store.Prune(ctx, idleExpiry, 0)
		require.Error(t, err)
		count, err := store.Prune(ctx, 26*time.Hour, 10)
		require.NoError(t, err)
		assert.Zero(t, count)
		count, err = store.Prune(ctx, idleExpiry, 1)
		require.NoError(t, err)
		assert.EqualValues(t, 1, count)
		var remaining []byte
		require.NoError(t, db.QueryRowContext(ctx, "SELECT destination FROM customer_metric_state WHERE destination IN (?, ?)", a[:], b[:]).Scan(&remaining))
		assert.Equal(t, b[:], remaining)
		count, err = store.Prune(ctx, idleExpiry, 10)
		require.NoError(t, err)
		assert.EqualValues(t, 1, count)
		assert.Equal(t, []byte{2}, read(t, store, c))
	})
	t.Run("prune during refresh", func(t *testing.T) {
		key := [32]byte{11}
		replace(t, store, key, []byte{1})
		_, err := db.ExecContext(ctx, "UPDATE customer_metric_state SET updated_at = UTC_TIMESTAMP(6) - INTERVAL 25 HOUR WHERE destination = ?", key[:])
		require.NoError(t, err)
		started := make(chan struct{})
		release := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			done <- store.Update(ctx, key, func(previous []byte, _ time.Time) ([]byte, error) {
				assert.Nil(t, previous)
				close(started)
				select {
				case <-release:
					return []byte{2}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			})
		}()
		select {
		case <-started:
		case err := <-done:
			t.Fatalf("refresh failed before callback: %v", err)
		}
		timer := time.AfterFunc(100*time.Millisecond, func() { close(release) })
		defer timer.Stop()
		count, err := NewMySQL(peer).Prune(ctx, idleExpiry, 1)
		require.NoError(t, <-done)
		require.NoError(t, err)
		assert.Zero(t, count)
		assert.Equal(t, []byte{2}, read(t, store, key))
	})
	t.Run("shard ownership", func(t *testing.T) { testPublisherLeases(t, db, peer) })
}

func BenchmarkMySQLContention(b *testing.B) {
	db, _ := metrictest.MySQL(b)
	_, err := db.ExecContext(b.Context(), Schema)
	require.NoError(b, err)
	_, err = db.ExecContext(b.Context(), PublisherSchema)
	require.NoError(b, err)
	store := NewMySQL(db)
	for _, writers := range []int{1, 4, 16} {
		b.Run(fmt.Sprintf("writers=%d", writers), func(b *testing.B) {
			ctx := b.Context()
			key := [32]byte{byte(writers)}
			replace(b, store, key, make([]byte, 4096))
			var wg sync.WaitGroup
			b.ResetTimer()
			for i := range writers {
				wg.Go(func() {
					for n := i; n < b.N; n += writers {
						err := store.Update(ctx, key, func(previous []byte, _ time.Time) ([]byte, error) {
							binary.BigEndian.PutUint64(previous, binary.BigEndian.Uint64(previous)+1)
							return previous, nil
						})
						if !assert.NoError(b, err) {
							return
						}
					}
				})
			}
			wg.Wait()
			b.StopTimer()
			require.Equal(b, uint64(b.N), binary.BigEndian.Uint64(read(b, store, key)))
		})
	}
}
