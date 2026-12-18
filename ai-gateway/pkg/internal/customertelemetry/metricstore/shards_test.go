package metricstore

import (
	"database/sql"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMySQL_ShardLimits(t *testing.T) {
	for _, tc := range []struct{ n, want int }{{0, 8}, {1, 1}, {256, 256}, {-1, 0}, {257, 0}} {
		m, err := NewMySQL(nil).WithShards(tc.n)
		if tc.want == 0 {
			require.ErrorIs(t, err, ErrShardCount)
			continue
		}
		require.NoError(t, err)
		assert.Equal(t, tc.want, m.shards)
	}
}

func testPublisherLeases(t *testing.T, db, peer *sql.DB) {
	ctx := t.Context()
	m := NewMySQL(db)
	a, b := m.NewPublisher(), NewMySQL(peer).NewPublisher()
	renew := func(p *Publisher) *LeasedStore {
		t.Helper()
		current, err := p.Renew(ctx)
		require.NoError(t, err)
		return current
	}
	count := func(s *LeasedStore) int {
		n := 0
		for _, token := range s.tokens {
			if token != "" {
				n++
			}
		}
		return n
	}
	// First member starts alone. A newcomer cannot steal an active lease.
	first := renew(a)
	require.Equal(t, 8, count(first))
	mismatched, err := m.WithShards(3)
	require.NoError(t, err)
	_, err = mismatched.NewPublisher().Renew(ctx)
	require.ErrorIs(t, err, ErrShardCount)
	err = mismatched.Update(ctx, [32]byte{}, func([]byte, time.Time) ([]byte, error) {
		t.Fatal("configuration mismatch must reject contributions before callback")
		return nil, nil
	})
	require.ErrorIs(t, err, ErrShardCount)

	require.Zero(t, count(renew(b)))
	left, right := renew(a), renew(b)
	require.Equal(t, 4, count(left))
	require.Equal(t, 4, count(right))
	for i, token := range left.tokens {
		require.NotEqual(t, token == "", right.tokens[i] == "")
		key := [32]byte{byte(i * 32)}
		if token == "" {
			require.ErrorIs(t, first.Check(ctx, key, time.Second), ErrLeaseLost)
		} else {
			require.Equal(t, first.tokens[i], token)
		}
	}
	_, err = db.ExecContext(ctx, "DELETE FROM customer_metric_state")
	require.NoError(t, err)
	for i := range 256 {
		replace(t, m, [32]byte{byte(i)}, []byte{byte(i)})
	}
	list := func(s *LeasedStore) [][32]byte {
		t.Helper()
		var cursor *[32]byte
		var keys [][32]byte
		for {
			page, err := s.List(ctx, cursor, 13)
			require.NoError(t, err)
			for _, key := range page {
				require.NoError(t, s.Check(ctx, key, time.Second))
				keys = append(keys, key)
			}
			require.LessOrEqual(t, len(keys), 256)
			if len(page) < 13 {
				break
			}
			cursor = &page[len(page)-1]
		}
		return keys
	}
	l, r := list(left), list(right)
	require.Len(t, l, 128)
	require.Len(t, r, 128)
	all, err := m.List(ctx, nil, 256)
	require.NoError(t, err)
	require.ElementsMatch(t, all, append(l, r...))

	// A near-expiry lease must not start a send that can outlive it.
	expire := func(p *Publisher, ms int) {
		t.Helper()
		_, err := db.ExecContext(ctx, `UPDATE customer_metric_publishers SET ownership=
            JSON_SET(ownership,?,`+millisSQL+`+?) WHERE singleton=1`, `$.members."`+p.id+`"`, ms)
		require.NoError(t, err)
	}
	expire(a, 1500)
	require.ErrorIs(t, left.Check(ctx, l[0], 3*time.Second), ErrLeaseLost)
	expire(a, -1)
	require.ErrorIs(t, left.Check(ctx, l[0], 0), ErrLeaseLost)
	takeover := renew(b)
	require.Equal(t, 8, count(takeover))
	require.NoError(t, takeover.Check(ctx, l[0], 3*time.Second))
	require.Equal(t, []byte{l[0][0]}, read(t, takeover, l[0]))
	err = left.Update(ctx, l[0], func([]byte, time.Time) ([]byte, error) {
		t.Fatal("stale owner must not reserve or acknowledge")
		return nil, nil
	})
	require.ErrorIs(t, err, ErrLeaseLost)
	require.NoError(t, b.Release(ctx))
	require.ErrorIs(t, takeover.Check(ctx, l[0], time.Second), ErrLeaseLost)
	again := renew(a)
	require.Equal(t, 8, count(again))
	require.NoError(t, again.Check(ctx, l[0], time.Second))
	require.ErrorIs(t, left.Check(ctx, l[0], time.Second), ErrLeaseLost, "even a returning owner must receive a fresh generation")
	require.NoError(t, a.Release(ctx))

	// Concurrent joins and renewals serialize across independent pools.
	for range 3 {
		var wg sync.WaitGroup
		var errA, errB error
		wg.Go(func() { left, errA = a.Renew(ctx) })
		wg.Go(func() { right, errB = b.Renew(ctx) })
		wg.Wait()
		require.NoError(t, errA)
		require.NoError(t, errB)
		for i, token := range left.tokens {
			require.False(t, token != "" && right.tokens[i] != "")
		}
	}
	require.Equal(t, 4, count(left))
	require.Equal(t, 4, count(right))
	require.NoError(t, a.Release(ctx))
	require.NoError(t, b.Release(ctx))
	_, err = db.ExecContext(ctx, "DELETE FROM customer_metric_publishers")
	require.NoError(t, err)
	odd, err := NewMySQL(db).WithShards(7)
	require.NoError(t, err)
	owner := odd.NewPublisher()
	require.Equal(t, all, list(renew(owner)))
	require.NoError(t, owner.Release(ctx))
}
