package trino

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"time"
)

// Listen opens the separately configured private endpoint. The caller owns
// Serve and shutdown alongside the ordinary Develop HTTP server.
func (c *Callbacks) Listen(address, directory string) (*http.Server, net.Listener, error) {
	addr, err := netip.ParseAddrPort(address)
	if err != nil || addr.Port() == 0 || !filepath.IsAbs(directory) {
		return nil, nil, errors.New("invalid Trino callback deployment")
	}
	cert, err := tls.LoadX509KeyPair(filepath.Join(directory, "server.crt"), filepath.Join(directory, "server.key"))
	if err != nil {
		return nil, nil, fmt.Errorf("load Trino callback server identity: %w", err)
	}
	ca, err := os.ReadFile(filepath.Join(directory, "client-ca.crt"))
	if err != nil {
		return nil, nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, nil, errors.New("invalid Trino callback client CA")
	}
	config := &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots}
	listener, err := tls.Listen("tcp", addr.String(), config)
	if err != nil {
		return nil, nil, err
	}
	server := &http.Server{Handler: c, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second}
	return server, listener, nil
}

func (c *Callbacks) Serve(ctx context.Context, listen, dir string) error {
	if listen == "" && dir == "" {
		return nil
	}
	server, listener, err := c.Listen(listen, dir)
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = server.Close() })
	defer stop()
	if err = server.Serve(listener); errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
