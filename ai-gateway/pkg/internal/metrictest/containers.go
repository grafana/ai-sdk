// Package metrictest runs disposable loopback fixtures for metric integration tests.
package metrictest

import (
	"context"
	"crypto/rand"
	"database/sql"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func container(t testing.TB, port string, env []string, args ...string) (string, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	host := os.Getenv("DOCKER_HOST")
	if host == "" || os.Getenv("DOCKER_CONTEXT") != "" {
		out, err := exec.CommandContext(ctx, "docker", "context", "inspect", "--format", "{{.Endpoints.docker.Host}}").Output()
		require.NoError(t, err)
		host = strings.TrimSpace(string(out))
	}
	require.True(t, strings.HasPrefix(host, "unix://"), "local Docker socket required")
	base := []string{"run", "--rm", "--detach", "--pull=never", "--publish", "127.0.0.1::" + port}
	cmd := exec.CommandContext(ctx, "docker", append(base, args...)...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.Output()
	require.NoError(t, err)
	id := strings.TrimSpace(string(out))
	require.Regexp(t, "^[a-f0-9]{64}$", id)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		assert.NoError(t, exec.CommandContext(ctx, "docker", "rm", "--force", id).Run())
	})
	addr, err := exec.CommandContext(ctx, "docker", "port", id, port+"/tcp").Output()
	require.NoError(t, err)
	address := strings.TrimSpace(string(addr))
	require.Regexp(t, "^127[.]0[.]0[.]1:[0-9]+$", address)
	return id, address
}

// MySQL starts an empty private database. Its DSN is only for local child test processes.
func MySQL(t testing.TB) (*sql.DB, string) {
	t.Helper()
	if os.Getenv("METRICSTORE_TEST_MYSQL") != "1" {
		t.Skip("set METRICSTORE_TEST_MYSQL=1 for local MySQL 8.4 tests")
	}
	password := rand.Text()
	id, addr := container(t, "3306", []string{"MYSQL_PASSWORD=" + password, "MYSQL_ROOT_PASSWORD=" + rand.Text()},
		"--tmpfs", "/var/lib/mysql", "-e", "MYSQL_DATABASE=metricstore", "-e", "MYSQL_USER=metricstore", "-e", "MYSQL_PASSWORD", "-e", "MYSQL_ROOT_PASSWORD", "mysql:8.4")
	require.Eventually(t, func() bool {
		return exec.CommandContext(t.Context(), "docker", "exec", id, "mysqladmin", "ping", "-h", "127.0.0.1", "--silent").Run() == nil
	}, 45*time.Second, 500*time.Millisecond)
	dsn := "metricstore:" + password + "@tcp(" + addr + ")/metricstore?timeout=2s&readTimeout=10s&writeTimeout=10s"
	db := Open(t, dsn)
	var version string
	require.NoError(t, db.QueryRowContext(t.Context(), "SELECT VERSION()").Scan(&version))
	require.True(t, strings.HasPrefix(version, "8.4."))
	t.Logf("MySQL %s", version)
	return db, dsn
}

// Open connects an independent test process or pool to the fixture.
func Open(t testing.TB, dsn string) *sql.DB {
	t.Helper()
	db, err := sql.Open("mysql", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	return db
}

// Mimir starts a single-process Mimir with ephemeral filesystem storage.
func Mimir(t testing.TB) string {
	t.Helper()
	_, addr := container(t, "8080", nil, "grafana/mimir:3.2.7",
		"-target=all",
		"-ingest-storage.enabled=false",
		"-server.http-listen-port=8080",
		"-ingester.ring.replication-factor=1",
		"-ingester.ring.min-ready-duration=0s",
		"-ingester.ring.final-sleep=0s",
		"-store-gateway.sharding-ring.replication-factor=1",
		"-blocks-storage.backend=filesystem",
		"-blocks-storage.filesystem.dir=/tmp/blocks",
		"-blocks-storage.tsdb.dir=/tmp/tsdb",
		"-blocks-storage.bucket-store.sync-dir=/tmp/sync",
		"-compactor.data-dir=/tmp/compactor",
		"-activity-tracker.filepath=/tmp/activity",
		"-ruler.rule-path=/tmp/rules",
		"-alertmanager.storage.path=/tmp/am",
		"-log.level=warn")
	url := "http://" + addr
	client := http.Client{Timeout: time.Second}
	require.Eventually(t, func() bool {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url+"/ready", nil)
		if err != nil {
			return false
		}
		resp, err := client.Do(req)
		if err != nil {
			return false
		}
		defer func() { _ = resp.Body.Close() }()
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode == http.StatusOK
	}, 45*time.Second, 500*time.Millisecond)
	return url
}
