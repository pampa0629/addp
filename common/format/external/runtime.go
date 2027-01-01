package external

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const RuntimeEngineType = "format_runtime"

var errInvalidOrigin = errors.New("public HTTPS format runtime origin required")

// RuntimeOrigin accepts an origin only. All paths are constructed by ADDP.
func RuntimeOrigin(raw string) (string, int, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawPath != "" || strings.ContainsAny(raw, "?#%") || strings.HasSuffix(u.Host, ":") {
		return "", 0, errInvalidOrigin
	}
	port := 443
	if u.Port() != "" {
		port, err = strconv.Atoi(u.Port())
		if err != nil || port < 1 || port > 65535 {
			return "", 0, errInvalidOrigin
		}
	}
	host := strings.ToLower(u.Hostname())
	if ip, err := netip.ParseAddr(host); err == nil {
		if !publicAddress(ip) {
			return "", 0, errInvalidOrigin
		}
		host = ip.String()
	} else if !strings.Contains(host, ".") || strings.ContainsAny(host, "[]:") || strings.HasSuffix(host, ".localhost") || host == "host.docker.internal" {
		return "", 0, errInvalidOrigin
	}
	return host, port, nil
}

func publicAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsGlobalUnicast() && !ip.IsPrivate() &&
		!netip.MustParsePrefix("100.64.0.0/10").Contains(ip) && !netip.MustParsePrefix("198.18.0.0/15").Contains(ip)
}

// Check the address of each actual dial, including after a DNS change. Do not
// inherit a proxy, client certificates, cookies or service credentials.
var runtimeTransport = &http.Transport{
	DialContext: (&net.Dialer{Timeout: 10 * time.Second, Control: func(_, addr string, _ syscall.RawConn) error {
		target, err := netip.ParseAddrPort(addr)
		if err != nil || !publicAddress(target.Addr()) {
			return errInvalidOrigin
		}
		return nil
	}}).DialContext,
	TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 120 * time.Second, IdleConnTimeout: 60 * time.Second,
}

func DiscoverRuntime(ctx context.Context, origin string) (*http.Response, error) {
	if _, _, err := RuntimeOrigin(origin); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(origin, "/")+"/api/formats", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	// RoundTrip does not follow redirects.
	return runtimeTransport.RoundTrip(req)
}
