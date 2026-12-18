package metricstore

import (
	"crypto/tls"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenDB_TransportAndPool(t *testing.T) {
	for _, tc := range []struct{ addr, serverName string }{
		{"127.0.0.1:3306", ""},
		{"[::1]:3306", ""},
		{"database.example:3306", "database.example"},
		{"192.0.2.8:3306", "192.0.2.8"},
		{"localhost:3306", "localhost"},
	} {
		t.Run(tc.addr, func(t *testing.T) {
			dsn := "test:synthetic@/password@tcp(" + tc.addr + ")/metrics"
			cfg, err := connectionConfig(dsn)
			require.NoError(t, err)
			if tc.serverName == "" {
				assert.Nil(t, cfg.TLS)
			} else {
				require.NotNil(t, cfg.TLS)
				assert.Equal(t, tc.serverName, cfg.TLS.ServerName)
				assert.False(t, cfg.TLS.InsecureSkipVerify)
				assert.GreaterOrEqual(t, cfg.TLS.MinVersion, uint16(tls.VersionTLS12))
				assert.False(t, cfg.AllowFallbackToPlaintext)
			}
			assert.Equal(t, time.Second, cfg.Timeout)
			db, err := OpenDB(dsn)
			require.NoError(t, err)
			assert.Equal(t, 0, db.Stats().OpenConnections)
			assert.Equal(t, 8, db.Stats().MaxOpenConnections)
			require.NoError(t, db.Close())
		})
	}
}

func TestOpenDB_RejectsUnsafeConfiguration(t *testing.T) {
	for _, dsn := range []string{
		"", "test:canary@/metrics", "test:canary@unix(/tmp/db)/metrics",
		"test:canary@tcp(:3306)/metrics", "test:canary@tcp(db:0)/metrics",
		"test:canary@tcp(db:3306)/", "test@tcp(db:3306)/metrics",
		"test:canary@tcp(db:3306)/metrics?tls=skip-verify",
		"test:canary@tcp(db:3306)/metrics?multiStatements=true",
		"test:canary@tcp(db:3306)/metrics\n",
	} {
		db, err := OpenDB(dsn)
		require.ErrorIs(t, err, errConfig)
		assert.NotContains(t, err.Error(), "canary")
		assert.Nil(t, db)
	}
}
