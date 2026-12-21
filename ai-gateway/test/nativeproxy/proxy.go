// Package nativeproxy serves a synthetic provider at its native authority in tests.
package nativeproxy

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"time"
)

// Proxy terminates CONNECT for allowlisted native authorities and serves a local handler.
// It never dials the original authority.
type Proxy struct {
	URL         string
	Certificate tls.Certificate
	proxy       *httptest.Server
	server      *http.Server
}

// Start serves a synthetic native provider at authority with a fresh test CA.
func Start(authority string, handler http.Handler, additionalHosts ...string) (*Proxy, error) {
	return StartAuthorities([]string{authority}, handler, additionalHosts...)
}

// StartAuthorities serves synthetic native providers with one test CA.
func StartAuthorities(authorities []string, handler http.Handler, additionalHosts ...string) (*Proxy, error) {
	hosts := make([]string, 0, len(authorities)+len(additionalHosts))
	allowed := make(map[string]bool, len(authorities))
	for _, authority := range authorities {
		host, _, err := net.SplitHostPort(authority)
		if err != nil {
			return nil, err
		}
		hosts = append(hosts, host)
		allowed[authority] = true
	}
	hosts = append(hosts, additionalHosts...)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	template := &x509.Certificate{
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	for _, host := range hosts {
		if ip := net.ParseIP(host); ip != nil {
			template.IPAddresses = append(template.IPAddresses, ip)
		} else {
			template.DNSNames = append(template.DNSNames, host)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	certificate := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: cert}
	tunnel := &tls.Config{Certificates: []tls.Certificate{certificate}, NextProtos: []string{"http/1.1"}, MinVersion: tls.VersionTLS12}
	connections := &listener{accept: make(chan net.Conn), closed: make(chan struct{})}
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Let streamed responses start before the forwarded request body is
			// consumed; otherwise the server closes the unread inbound body while
			// the inner transport is still confirming its EOF.
			_ = http.NewResponseController(w).EnableFullDuplex()
			handler.ServeHTTP(w, r)
		}),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() { _ = server.Serve(connections) }()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || !allowed[r.Host] {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		connection, buffered, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		if _, err := buffered.WriteString("HTTP/1.1 200 Connection established\r\n\r\n"); err != nil || buffered.Flush() != nil {
			_ = connection.Close()
			return
		}
		select {
		case connections.accept <- tls.Server(connection, tunnel):
		case <-connections.closed:
			_ = connection.Close()
		}
	}))
	return &Proxy{URL: proxy.URL, Certificate: certificate, proxy: proxy, server: server}, nil
}

// Close ends the proxy and its accepted tunnels.
func (p *Proxy) Close() {
	p.proxy.Close()
	_ = p.server.Close()
}

type listener struct {
	accept chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func (l *listener) Accept() (net.Conn, error) {
	select {
	case connection := <-l.accept:
		return connection, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *listener) Close() error   { l.once.Do(func() { close(l.closed) }); return nil }
func (l *listener) Addr() net.Addr { return &net.TCPAddr{} }
