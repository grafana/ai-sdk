package metricstore

import (
	"crypto/tls"
	"database/sql"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
)

var errConfig = errors.New("metricstore: invalid MySQL configuration")

// OpenDB builds a lazy, host-owned pool. Only a literal loopback address
// (e.g. a local database proxy) may run without verified TLS. The operator
// supplies credentials and the address, never driver flags or SQL parameters.
func OpenDB(dsn string) (*sql.DB, error) {
	cfg, err := connectionConfig(dsn)
	if err != nil {
		return nil, err
	}
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, errConfig
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(2)
	db.SetConnMaxIdleTime(time.Minute)
	db.SetConnMaxLifetime(5 * time.Minute)
	return db, nil
}

func connectionConfig(dsn string) (*mysql.Config, error) {
	// The driver otherwise defaults missing addresses to localhost. Reject
	// options before parsing so even invalid input cannot configure the driver.
	address, hasTCP := strings.CutPrefix(dsn[strings.LastIndexByte(dsn, '@')+1:], "tcp(")
	endpoint, schema, ok := strings.Cut(address, ")/")
	host, port, err := net.SplitHostPort(endpoint)
	number, portErr := strconv.ParseUint(port, 10, 16)
	if !hasTCP || !ok || err != nil || host == "" || portErr != nil || number == 0 || schema == "" || strings.ContainsAny(schema, "/?") || strings.ContainsAny(dsn, "\r\n") {
		return nil, errConfig
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil || cfg.User == "" || cfg.Passwd == "" || cfg.DBName == "" || cfg.Net != "tcp" || cfg.Addr != endpoint {
		return nil, errConfig
	}
	if !net.ParseIP(host).IsLoopback() {
		cfg.TLS = &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	}
	cfg.Logger = &mysql.NopLogger{}
	cfg.Timeout = time.Second
	cfg.ReadTimeout = 2 * time.Second
	cfg.WriteTimeout = 2 * time.Second
	return cfg, nil
}
