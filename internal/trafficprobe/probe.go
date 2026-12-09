package trafficprobe

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/idna"
)

const maxResponseBytes = 1 << 20

// HTTPSProbe describes an operator-controlled HTTPS endpoint that confirms
// end-to-end traffic delivery through a local Xray SOCKS5 inbound.
type HTTPSProbe struct {
	URL                 string
	ExpectedStatus      int
	ExpectedBodyContains string
	Timeout             time.Duration
	RootCAs             *x509.CertPool
}

// Result contains non-sensitive evidence that the remote HTTPS endpoint
// completed a verified TLS handshake and returned the expected HTTP response.
type Result struct {
	StatusCode  int
	Duration    time.Duration
	TLSVersion  string
	PeerSubject string
}

// HTTPSViaSOCKS performs a real HTTPS GET through a local, unauthenticated
// SOCKS5 proxy. The destination hostname is passed to SOCKS5 for resolution by
// Xray, so this also exercises Xray's DNS path. Redirects are never followed.
func HTTPSViaSOCKS(ctx context.Context, socksAddress string, probe HTTPSProbe) (Result, error) {
	if ctx == nil {
		return Result{}, errors.New("probe context is required")
	}
	target, err := validateProbe(probe)
	if err != nil {
		return Result{}, err
	}
	socksAddress, err = normalizeSOCKSAddress(socksAddress)
	if err != nil {
		return Result{}, err
	}
	timeout := probe.Timeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	if timeout < time.Second || timeout > 60*time.Second {
		return Result{}, errors.New("probe timeout must be between 1 and 60 seconds")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	transport := &http.Transport{
		DialContext: func(dialCtx context.Context, _, _ string) (net.Conn, error) {
			return dialSOCKS5(dialCtx, socksAddress, target.Hostname(), target.Port())
		},
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
			RootCAs:    probe.RootCAs,
			ServerName: target.Hostname(),
		},
		DisableKeepAlives: true,
		ForceAttemptHTTP2: false,
		MaxResponseHeaderBytes: 64 << 10,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return Result{}, errors.New("create HTTPS probe request failed")
	}
	request.Header.Set("Accept", "text/plain, application/json")
	request.Header.Set("User-Agent", "RouteWeaver-TrafficProbe/1.0")

	started := time.Now()
	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return Result{}, fmt.Errorf("HTTPS traffic probe timed out or was cancelled: %w", ctx.Err())
		}
		return Result{}, errors.New("HTTPS traffic probe could not complete through the Xray SOCKS5 inbound")
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return Result{}, errors.New("read HTTPS probe response failed")
	}
	if len(body) > maxResponseBytes {
		return Result{}, errors.New("HTTPS probe response exceeds 1 MiB")
	}
	if response.StatusCode != probe.ExpectedStatus {
		return Result{}, fmt.Errorf("HTTPS probe returned status %d, expected %d", response.StatusCode, probe.ExpectedStatus)
	}
	if probe.ExpectedBodyContains != "" && !strings.Contains(string(body), probe.ExpectedBodyContains) {
		return Result{}, errors.New("HTTPS probe response did not contain the expected marker")
	}
	if response.TLS == nil || len(response.TLS.PeerCertificates) == 0 {
		return Result{}, errors.New("HTTPS probe did not complete a verified TLS handshake")
	}
	return Result{
		StatusCode: response.StatusCode,
		Duration: time.Since(started),
		TLSVersion: tlsVersionName(response.TLS.Version),
		PeerSubject: response.TLS.PeerCertificates[0].Subject.String(),
	}, nil
}

// ValidateHTTPSProbe checks probe input without opening a network connection.
func ValidateHTTPSProbe(probe HTTPSProbe) error {
	_, err := validateProbe(probe)
	return err
}

// ValidateSOCKSAddress checks that the proxy is bound to a local loopback
// address and has a valid TCP port. It performs no network connection.
func ValidateSOCKSAddress(address string) error {
	return validateSOCKSAddress(address)
}

func validateProbe(probe HTTPSProbe) (*url.URL, error) {
	target, err := url.Parse(probe.URL)
	if err != nil || target.Scheme != "https" || target.Hostname() == "" ||
		target.User != nil || target.Fragment != "" {
		return nil, errors.New("probe URL must be an HTTPS URL without credentials or fragment")
	}
	portText := target.Port()
	if portText == "" {
		portText = "443"
		target.Host = net.JoinHostPort(target.Hostname(), portText)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return nil, errors.New("probe URL contains an invalid port")
	}
	host := target.Hostname()
	if net.ParseIP(host) == nil {
		ascii, err := idna.Lookup.ToASCII(host)
		if err != nil || ascii == "" {
			return nil, errors.New("probe URL contains an invalid hostname")
		}
		host = ascii
	}
	target.Host = net.JoinHostPort(host, portText)
	if probe.ExpectedStatus < 200 || probe.ExpectedStatus > 599 {
		return nil, errors.New("expected HTTP status must be between 200 and 599")
	}
	if len(probe.ExpectedBodyContains) > 4096 {
		return nil, errors.New("expected response marker exceeds 4096 bytes")
	}
	return target, nil
}

func normalizeSOCKSAddress(address string) (string, error) {
	if err := validateSOCKSAddress(address); err != nil {
		return "", err
	}
	host, port, _ := net.SplitHostPort(address)
	if host == "localhost" {
		return net.JoinHostPort("127.0.0.1", port), nil
	}
	return net.JoinHostPort(host, port), nil
}

func validateSOCKSAddress(address string) error {
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		return errors.New("SOCKS5 address must be a loopback host and explicit port")
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return errors.New("SOCKS5 address contains an invalid port")
	}
	if host == "localhost" {
		return nil
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || !ip.IsLoopback() {
		return errors.New("SOCKS5 proxy must listen on localhost or a loopback IP")
	}
	return nil
}

func dialSOCKS5(ctx context.Context, proxyAddress, host, portText string) (net.Conn, error) {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "tcp", proxyAddress)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = connection.Close()
		}
	}()
	if deadline, exists := ctx.Deadline(); exists {
		_ = connection.SetDeadline(deadline)
	}
	if err := writeAll(connection, []byte{0x05, 0x01, 0x00}); err != nil {
		return nil, err
	}
	var greeting [2]byte
	if _, err := io.ReadFull(connection, greeting[:]); err != nil {
		return nil, err
	}
	if greeting != [2]byte{0x05, 0x00} {
		return nil, errors.New("SOCKS5 proxy does not support unauthenticated connections")
	}
	request := []byte{0x05, 0x01, 0x00}
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		if ip.Is4() {
			request = append(request, 0x01)
			bytes := ip.As4()
			request = append(request, bytes[:]...)
		} else {
			request = append(request, 0x04)
			bytes := ip.As16()
			request = append(request, bytes[:]...)
		}
	} else {
		ascii, err := idna.Lookup.ToASCII(host)
		if err != nil || len(ascii) == 0 || len(ascii) > 255 {
			return nil, errors.New("probe destination hostname is invalid")
		}
		request = append(request, 0x03, byte(len(ascii)))
		request = append(request, ascii...)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return nil, errors.New("probe destination port is invalid")
	}
	var portBytes [2]byte
	binary.BigEndian.PutUint16(portBytes[:], uint16(port))
	request = append(request, portBytes[:]...)
	if err := writeAll(connection, request); err != nil {
		return nil, err
	}
	var reply [4]byte
	if _, err := io.ReadFull(connection, reply[:]); err != nil {
		return nil, err
	}
	if reply[0] != 0x05 || reply[2] != 0x00 {
		return nil, errors.New("SOCKS5 proxy returned an invalid CONNECT response")
	}
	if reply[1] != 0x00 {
		return nil, fmt.Errorf("SOCKS5 CONNECT failed with reply code %d", reply[1])
	}
	switch reply[3] {
	case 0x01:
		var discard [4]byte
		if _, err := io.ReadFull(connection, discard[:]); err != nil { return nil, err }
	case 0x04:
		var discard [16]byte
		if _, err := io.ReadFull(connection, discard[:]); err != nil { return nil, err }
	case 0x03:
		var length [1]byte
		if _, err := io.ReadFull(connection, length[:]); err != nil { return nil, err }
		discard := make([]byte, int(length[0]))
		if _, err := io.ReadFull(connection, discard); err != nil { return nil, err }
	default:
		return nil, errors.New("SOCKS5 proxy returned an invalid address type")
	}
	var boundPort [2]byte
	if _, err := io.ReadFull(connection, boundPort[:]); err != nil { return nil, err }
	_ = connection.SetDeadline(time.Time{})
	ok = true
	return connection, nil
}

func writeAll(writer io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := writer.Write(data)
		if err != nil { return err }
		if n == 0 { return io.ErrShortWrite }
		data = data[n:]
	}
	return nil
}

func tlsVersionName(version uint16) string {
	switch version {
	case tls.VersionTLS13:
		return "TLS 1.3"
	case tls.VersionTLS12:
		return "TLS 1.2"
	default:
		return fmt.Sprintf("TLS version 0x%04x", version)
	}
}
