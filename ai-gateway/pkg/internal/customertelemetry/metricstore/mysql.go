package metricstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync/atomic"
	"time"
)

// Schema provisions the isolated MySQL 8.4 table manually. The runtime user
// needs SELECT, INSERT, UPDATE and DELETE. All DATETIME values are UTC.
const Schema = `CREATE TABLE customer_metric_state (
	destination BINARY(32) PRIMARY KEY,
	payload MEDIUMBLOB CHECK (OCTET_LENGTH(payload) <= 1048576),
	updated_at DATETIME(6) NOT NULL,
	publishable BOOLEAN NOT NULL DEFAULT TRUE,
	INDEX publication (publishable, destination, updated_at),
	INDEX expiry (updated_at, destination)
) ENGINE=InnoDB`

// MySQL serializes writers across processes sharing one database.
type MySQL struct {
	db       *sql.DB
	shards   int
	verified atomic.Bool
}

// NewMySQL uses the caller's primary database pool without opening connections,
// running migrations or taking ownership of the pool.
func NewMySQL(db *sql.DB) *MySQL {
	return &MySQL{db: db, shards: DefaultShards}
}

// Update locks even an absent key via a provisional insert. A separate
// statement samples the database clock after any lock wait.
func (m *MySQL) Update(ctx context.Context, key [32]byte, fn func([]byte, time.Time) ([]byte, error)) error {
	return m.update(ctx, key, fn, nil)
}

func (m *MySQL) update(ctx context.Context, key [32]byte, fn func([]byte, time.Time) ([]byte, error), lease *LeasedStore) error {
	if err := m.checkDomain(ctx); err != nil {
		return err
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("metricstore: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.ExecContext(ctx, `INSERT INTO customer_metric_state (destination, updated_at)
		VALUES (?, UTC_TIMESTAMP(6)) ON DUPLICATE KEY UPDATE destination = destination`, key[:])
	if err != nil {
		return fmt.Errorf("metricstore: lock destination: %w", err)
	}

	var previous []byte
	var micros int64
	err = tx.QueryRowContext(ctx, `SELECT
		IF(updated_at > UTC_TIMESTAMP(6) - INTERVAL 1 DAY, payload, NULL),
		TIMESTAMPDIFF(MICROSECOND, '1970-01-01', UTC_TIMESTAMP(6))
		FROM customer_metric_state WHERE destination = ? FOR UPDATE`, key[:]).Scan(&previous, &micros)
	if err != nil {
		return fmt.Errorf("metricstore: read state: %w", err)
	}

	if lease != nil {
		if err := lease.check(ctx, tx, key, 0); err != nil {
			return err
		}
	}
	next, err := fn(previous, time.UnixMicro(micros).UTC())
	if err != nil && err != ErrSuspend {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	switch {
	case err == ErrSuspend && previous != nil:
		_, err = tx.ExecContext(ctx, "UPDATE customer_metric_state SET publishable = FALSE WHERE destination = ?", key[:])
	case err == ErrSuspend || next == nil:
		return tx.Rollback()
	case len(next) > maxPayload:
		return ErrTooLarge
	default:
		_, err = tx.ExecContext(ctx, `UPDATE customer_metric_state
			SET payload = ?, publishable = TRUE, updated_at = UTC_TIMESTAMP(6) WHERE destination = ?`, next, key[:])
	}
	if err != nil {
		return fmt.Errorf("metricstore: write state: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("%w: %w", ErrCommitUnknown, err)
	}
	return nil
}

// Prune deletes at most limit expired records in oldest-first order. The age
// must cover the full idle lifetime, and limit must be positive. Selecting
// candidates without locks avoids deadlocks from taking the expiry index
// before the primary key. Each delete rechecks age under the primary key
// lock and commits independently, so an error can leave partial progress.
func (m *MySQL) Prune(ctx context.Context, age time.Duration, limit int) (int64, error) {
	if age < idleExpiry || limit <= 0 {
		return 0, errors.New("metricstore: prune requires age >= 24h and positive limit")
	}
	rows, err := m.db.QueryContext(ctx, `SELECT destination FROM customer_metric_state
		WHERE updated_at <= UTC_TIMESTAMP(6) - INTERVAL ? MICROSECOND
		ORDER BY updated_at, destination LIMIT ?`, age.Microseconds(), limit)
	if err != nil {
		return 0, fmt.Errorf("metricstore: select expired destinations: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var keys [][]byte
	for rows.Next() {
		var key []byte
		if err := rows.Scan(&key); err != nil {
			return 0, fmt.Errorf("metricstore: scan expired destination: %w", err)
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("metricstore: read expired destinations: %w", err)
	}

	var deleted int64
	for _, key := range keys {
		result, err := m.db.ExecContext(ctx, `DELETE FROM customer_metric_state
			WHERE destination = ? AND updated_at <= UTC_TIMESTAMP(6) - INTERVAL ? MICROSECOND`, key, age.Microseconds())
		if err != nil {
			return deleted, fmt.Errorf("metricstore: prune: %w", err)
		}
		n, err := result.RowsAffected()
		if err != nil {
			return deleted, fmt.Errorf("metricstore: count deletions: %w", err)
		}
		deleted += n
	}
	return deleted, nil
}

// List uses the publication index for pagination without offset scans.
func (m *MySQL) List(ctx context.Context, after *[32]byte, limit int) ([][32]byte, error) {
	return m.list(ctx, after, limit, 0, 255)
}

func (m *MySQL) list(ctx context.Context, after *[32]byte, limit, lo, hi int) ([][32]byte, error) {
	if limit <= 0 {
		return nil, ErrCapacity
	}
	query := "SELECT destination FROM customer_metric_state WHERE publishable = TRUE AND updated_at > UTC_TIMESTAMP(6) - INTERVAL 1 DAY"
	start := [32]byte{byte(lo)}
	query += " AND destination >= ?"
	args := []any{start[:]}
	if hi < 255 {
		end := [32]byte{byte(hi + 1)}
		query += " AND destination < ?"
		args = append(args, end[:])
	}
	if after != nil {
		query += " AND destination > ?"
		args = append(args, after[:])
	}
	rows, err := m.db.QueryContext(ctx, query+" ORDER BY destination LIMIT ?", append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var keys [][32]byte
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if len(raw) != 32 {
			return nil, errors.New("metricstore: invalid destination key")
		}
		keys = append(keys, [32]byte(raw))
	}
	return keys, rows.Err()
}
