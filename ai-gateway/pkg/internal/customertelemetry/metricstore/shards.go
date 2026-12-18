package metricstore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"
)

const (
	// DefaultShards applies to the shared publisher domain when no count is supplied.
	DefaultShards = 8
	// MaxShards limits publication ranges to one per first byte of a destination hash.
	MaxShards  = 256
	leaseTTL   = 90 * time.Second
	maxMembers = 1024
)

// PublisherSchema is provisioned alongside Schema. One coordination row per
// database serializes membership changes, never producer contributions.
const PublisherSchema = `CREATE TABLE customer_metric_publishers (
    singleton TINYINT PRIMARY KEY CHECK (singleton = 1),
    shard_count SMALLINT UNSIGNED NOT NULL CHECK (shard_count BETWEEN 1 AND 256),
    ownership JSON NOT NULL
) ENGINE=InnoDB`

var (
	// ErrShardCount rejects invalid settings or disagreement with the durable domain.
	ErrShardCount = errors.New("metricstore: inconsistent shard count")
	// ErrLeaseLost prevents new publications after expiration or handoff.
	ErrLeaseLost = errors.New("metricstore: publisher no longer owns shard")
)

// WithShards configures an independent view of the same pool, without I/O.
// A domain must be drained before resetting the persistent shard count.
func (m *MySQL) WithShards(count int) (*MySQL, error) {
	if count == 0 {
		count = DefaultShards
	}
	if count < 1 || count > MaxShards {
		return nil, ErrShardCount
	}
	return &MySQL{db: m.db, shards: count}, nil
}

func (m *MySQL) checkDomain(ctx context.Context) error {
	if m.verified.Load() {
		return nil
	}
	_, err := m.db.ExecContext(ctx, `INSERT INTO customer_metric_publishers (singleton, shard_count, ownership)
        VALUES (1, ?, JSON_OBJECT()) ON DUPLICATE KEY UPDATE singleton = singleton`, m.shards)
	if err != nil {
		return err
	}
	var count int
	if err := m.db.QueryRowContext(ctx, "SELECT shard_count FROM customer_metric_publishers WHERE singleton=1").Scan(&count); err != nil {
		return err
	}
	if count != m.shards {
		return ErrShardCount
	}
	m.verified.Store(true)
	return nil
}

type shardOwner struct {
	Owner string `json:"owner"`
	Token string `json:"token"`
}

type coordination struct {
	Members map[string]int64 `json:"members"`
	Leases  []shardOwner     `json:"leases"`
}

// Publisher participates in the shared domain for one delivery lifetime.
type Publisher struct {
	store *MySQL
	id    string
}

// NewPublisher assigns a cryptographically random internal identity.
func (m *MySQL) NewPublisher() *Publisher {
	return &Publisher{store: m, id: rand.Text()}
}

// LeasedStore bounds a publication cycle to the owned ranges. The owner must
// finish all sends before renewing or relinquishing ownership.
type LeasedStore struct {
	publisher *Publisher
	tokens    []string
}

// Renew refreshes the member heartbeat and cooperatively rebalances shards.
func (p *Publisher) Renew(ctx context.Context) (*LeasedStore, error) {
	return p.coordinate(ctx, false)
}

// Release relinquishes this publisher's shards after all sends have stopped.
func (p *Publisher) Release(ctx context.Context) error {
	_, err := p.coordinate(ctx, true)
	return err
}

func (p *Publisher) coordinate(ctx context.Context, leave bool) (*LeasedStore, error) {
	m := p.store
	if err := m.checkDomain(ctx); err != nil {
		return nil, err
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var data []byte
	if err := tx.QueryRowContext(ctx, "SELECT ownership FROM customer_metric_publishers WHERE singleton=1 AND shard_count=? FOR UPDATE", m.shards).Scan(&data); err != nil {
		return nil, err
	}
	var now int64
	if err := tx.QueryRowContext(ctx, "SELECT "+millisSQL).Scan(&now); err != nil {
		return nil, err
	}
	state := coordination{Members: make(map[string]int64), Leases: make([]shardOwner, m.shards)}
	if json.Unmarshal(data, &state) != nil || len(state.Leases) != m.shards || state.Members == nil {
		return nil, ErrShardCount
	}
	for id, until := range state.Members {
		if until <= now || (leave && id == p.id) {
			delete(state.Members, id)
		}
	}
	for i, lease := range state.Leases {
		if _, alive := state.Members[lease.Owner]; !alive {
			state.Leases[i] = shardOwner{}
		}
	}
	if !leave {
		if _, present := state.Members[p.id]; !present && len(state.Members) >= maxMembers {
			return nil, ErrCapacity
		}
		state.Members[p.id] = now + leaseTTL.Milliseconds()
	}
	members := slices.Sorted(maps.Keys(state.Members))
	view := &LeasedStore{publisher: p, tokens: make([]string, m.shards)}
	for i, lease := range state.Leases {
		if len(members) == 0 {
			break
		}
		assigned := members[i%len(members)]
		// A joining node cannot take a live shard. Only the current owner
		// can return it between cycles. A crash is recovered via expiry.
		if lease.Owner == p.id && assigned != p.id {
			state.Leases[i] = shardOwner{}
		}
		if !leave && assigned == p.id {
			if lease.Owner == "" {
				state.Leases[i] = shardOwner{Owner: p.id, Token: rand.Text()}
			}
			if state.Leases[i].Owner == p.id {
				view.tokens[i] = state.Leases[i].Token
			}
		}
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE customer_metric_publishers SET ownership=? WHERE singleton=1", raw); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return view, nil
}

const millisSQL = "TIMESTAMPDIFF(MICROSECOND,'1970-01-01',UTC_TIMESTAMP(6)) DIV 1000"

type rowReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// Check verifies the original lease generation and time remaining against
// the primary clock before each HTTP attempt, including exporter retries.
func (s *LeasedStore) Check(ctx context.Context, key [32]byte, budget time.Duration) error {
	return s.check(ctx, s.publisher.store.db, key, budget)
}

func (s *LeasedStore) check(ctx context.Context, q rowReader, key [32]byte, budget time.Duration) error {
	i := int(key[0]) * len(s.tokens) / 256
	if s.tokens[i] == "" {
		return ErrLeaseLost
	}
	var ok bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM customer_metric_publishers
        WHERE singleton=1 AND shard_count=?
        AND JSON_UNQUOTE(JSON_EXTRACT(ownership, ?))=?
        AND CAST(JSON_EXTRACT(ownership, ?) AS SIGNED) > `+millisSQL+` + ?)`,
		len(s.tokens), fmt.Sprintf("$.leases[%d].token", i), s.tokens[i],
		`$.members."`+s.publisher.id+`"`, budget.Milliseconds()).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return ErrLeaseLost
	}
	return ctx.Err()
}

// Update rechecks ownership under the destination lock, before reservation
// or acknowledgment. No database lock is held during HTTP.
func (s *LeasedStore) Update(ctx context.Context, key [32]byte, fn func([]byte, time.Time) ([]byte, error)) error {
	return s.publisher.store.update(ctx, key, fn, s)
}

// List scans only owned primary key ranges, in destination order.
func (s *LeasedStore) List(ctx context.Context, after *[32]byte, limit int) ([][32]byte, error) {
	if limit <= 0 {
		return nil, ErrCapacity
	}
	var keys [][32]byte
	count := len(s.tokens)
	for i, token := range s.tokens {
		if token == "" {
			continue
		}
		lo := (i*256 + count - 1) / count
		hi := ((i+1)*256+count-1)/count - 1
		if after != nil && int(after[0]) > hi {
			continue
		}
		page, err := s.publisher.store.list(ctx, after, limit-len(keys), lo, hi)
		if err != nil {
			return nil, err
		}
		keys = append(keys, page...)
		if len(keys) == limit {
			break
		}
	}
	return keys, nil
}
