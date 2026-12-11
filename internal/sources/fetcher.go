package sources

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type FetchOptions struct {
	Timeout       time.Duration
	MaxBytes      int64
	MaxRedirects  int
	Resolver      *net.Resolver
}

type FetchResult struct {
	URL          string
	StatusCode   int
	ContentType  string
	Body         []byte
	DownloadedAt time.Time
	Verification  *SignatureMetadata
}

var deniedPrefixes = mustPrefixes(
	"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8",
	"169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24",
	"192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24",
	"203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4",
	"::/128", "::1/128", "::ffff:0:0/96", "64:ff9b:1::/48", "100::/64",
	"2001:db8::/32", "fc00::/7", "fe80::/10", "ff00::/8",
)

func mustPrefixes(values ...string) []netip.Prefix {
	result := make([]netip.Prefix, 0, len(values))
	for _, value := range values {
		result = append(result, netip.MustParsePrefix(value))
	}
	return result
}

// IsPublicSourceIP rejects addresses that must never be used by a public feed fetcher.
func IsPublicSourceIP(address netip.Addr) bool {
	if !address.IsValid() {
		return false
	}
	address = address.Unmap()
	if !address.IsGlobalUnicast() || address.IsPrivate() || address.IsLoopback() ||
		address.IsLinkLocalUnicast() || address.IsLinkLocalMulticast() ||
		address.IsMulticast() || address.IsUnspecified() {
		return false
	}
	for _, prefix := range deniedPrefixes {
		if prefix.Contains(address) {
			return false
		}
	}
	// Only globally allocated unicast IPv6 space is accepted.
	if address.Is6() && !netip.MustParsePrefix("2000::/3").Contains(address) {
		return false
	}
	return true
}

// FetchHTTPS downloads a bounded response from a public HTTPS endpoint.
// DNS results are checked and the validated IP is used for the actual TCP dial,
// preventing a second DNS lookup from redirecting the connection to a private host.
func FetchHTTPS(ctx context.Context, rawURL string, options FetchOptions) (FetchResult, error) {
	if options.Timeout <= 0 {
		options.Timeout = 30 * time.Second
	}
	if options.MaxBytes <= 0 {
		options.MaxBytes = 25 << 20
	}
	if options.MaxRedirects <= 0 {
		options.MaxRedirects = 5
	}
	if options.Resolver == nil {
		options.Resolver = net.DefaultResolver
	}
	parsed, err := validateHTTPSURL(rawURL)
	if err != nil {
		return FetchResult{}, err
	}

	dialer := &net.Dialer{Timeout: options.Timeout, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy: nil,
		TLSHandshakeTimeout: options.Timeout,
		ResponseHeaderTimeout: options.Timeout,
		IdleConnTimeout: 30 * time.Second,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, fmt.Errorf("split destination address: %w", err)
			}
			ips, err := options.Resolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, fmt.Errorf("resolve source host %q: %w", host, err)
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("source host %q resolved to no addresses", host)
			}
			var lastErr error
			for _, candidate := range ips {
				ip, ok := netip.AddrFromSlice(candidate.IP)
				if !ok || !IsPublicSourceIP(ip) {
					return nil, fmt.Errorf("source host %q resolved to a non-public IP address %q", host, candidate.IP)
				}
				conn, dialErr := dialer.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), port))
				if dialErr == nil {
					return conn, nil
				}
				lastErr = dialErr
			}
			return nil, fmt.Errorf("connect to source host %q: %w", host, lastErr)
		},
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Transport: transport,
		Timeout: options.Timeout,
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if len(via) > options.MaxRedirects {
				return fmt.Errorf("source exceeded redirect limit (%d)", options.MaxRedirects)
			}
			if _, err := validateHTTPSURL(request.URL.String()); err != nil {
				return fmt.Errorf("unsafe redirect: %w", err)
			}
			return nil
		},
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return FetchResult{}, fmt.Errorf("create source request: %w", err)
	}
	request.Header.Set("User-Agent", "RouteWeaver-SourceFetcher/0.1")
	request.Header.Set("Accept", "text/plain, application/octet-stream, */*")
	response, err := client.Do(request)
	if err != nil {
		return FetchResult{}, fmt.Errorf("fetch source: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return FetchResult{}, fmt.Errorf("source returned HTTP status %s", response.Status)
	}
	if response.ContentLength > options.MaxBytes {
		return FetchResult{}, fmt.Errorf("source response exceeds maximum size of %d bytes", options.MaxBytes)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, options.MaxBytes+1))
	if err != nil {
		return FetchResult{}, fmt.Errorf("read source response: %w", err)
	}
	if int64(len(body)) > options.MaxBytes {
		return FetchResult{}, fmt.Errorf("source response exceeds maximum size of %d bytes", options.MaxBytes)
	}
	if len(body) == 0 {
		return FetchResult{}, fmt.Errorf("source returned an empty response")
	}
	return FetchResult{
		URL: response.Request.URL.String(), StatusCode: response.StatusCode,
		ContentType: response.Header.Get("Content-Type"), Body: body,
		DownloadedAt: time.Now().UTC(),
	}, nil
}

func validateHTTPSURL(raw string) (*url.URL, error) {
	parsed, err := url.ParseRequestURI(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid source URL: %w", err)
	}
	if parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil {
		return nil, fmt.Errorf("source URL must be HTTPS, include a hostname and contain no user info")
	}
	if strings.Contains(raw, "#") || parsed.Fragment != "" {
		return nil, fmt.Errorf("source URL must not contain a fragment")
	}
	port := parsed.Port()
	if port != "" {
		value, err := strconv.Atoi(port)
		if err != nil || value < 1 || value > 65535 {
			return nil, fmt.Errorf("source URL contains an invalid port")
		}
	}
	host := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
	if ip, err := netip.ParseAddr(host); err == nil && !IsPublicSourceIP(ip) {
		return nil, fmt.Errorf("source URL resolves to a non-public IP address")
	}
	return parsed, nil
}
