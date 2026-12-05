package remote

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"syscall"
	"time"
)

// maxRedirects bounds how many redirects a remote upload fetch
// will follow.
const maxRedirects = 5

// ErrInvalidURL is returned for URLs that are not absolute http(s) URLs
// with a host.
var ErrInvalidURL = errors.New("invalid remote URL")

// Client builds the client used to fetch a remote upload. It
// is a variable so tests can substitute a transport that does not use the
// network; production always uses NewClient.
var Client = NewClient

// ValidateURL parses raw and accepts only absolute http(s) URLs with a
// host. Literal IP hosts in blocked ranges are refused here; hostnames and
// redirect targets are refused at dial time instead (see DialControl).
func ValidateURL(raw string, allowPrivate bool) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, ErrInvalidURL
	}
	if err := ValidateURLSyntax(u); err != nil {
		return nil, err
	}
	if !allowPrivate {
		if ip := net.ParseIP(u.Hostname()); ip != nil && IsForbiddenIP(ip) {
			return nil, ErrInvalidURL
		}
	}
	return u, nil
}

// ValidateURLSyntax checks that u is an absolute http(s) URL with a
// host. It does not look at the address the host resolves to.
func ValidateURLSyntax(u *url.URL) error {
	if u == nil || u.Host == "" || u.Hostname() == "" {
		return ErrInvalidURL
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ErrInvalidURL
	}
	return nil
}

// IsForbiddenIP reports whether ip is a loopback, private, link-local,
// unique-local, multicast, unspecified or IPv4-mapped form of those addresses,
// or one of the blocks that are not publicly routable but that net.IP's own
// predicates let through.
func IsForbiddenIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	// Normalize IPv4-mapped IPv6 addresses (::ffff:127.0.0.1) to IPv4.
	if v4 := ip.To4(); v4 != nil {
		return IsForbiddenIPv4(v4)
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsInterfaceLocalMulticast() {
		return true
	}
	// Reject broadcast, reserved and other non-global-unicast addresses.
	if !ip.IsGlobalUnicast() {
		return true
	}
	// Unique local addresses fc00::/7.
	if len(ip) == net.IPv6len && ip[0]&0xfe == 0xfc {
		return true
	}
	if len(ip) == net.IPv6len {
		// IPv4-compatible (::a.b.c.d) and NAT64 (64:ff9b::a.b.c.d) addresses
		// carry an IPv4 address in their last four bytes.
		embedded := net.IP{ip[12], ip[13], ip[14], ip[15]}
		compatible := isZeroPrefix(ip[:12])
		nat64 := ip[0] == 0 && ip[1] == 0x64 && ip[2] == 0xff && ip[3] == 0x9b && isZeroPrefix(ip[4:12])
		if (compatible || nat64) && IsForbiddenIPv4(embedded) {
			return true
		}
		switch {
		case ip[0] == 0 && ip[1] == 0x64 && ip[2] == 0xff && ip[3] == 0x9b && ip[4] == 0 && ip[5] == 1:
			// the local-use NAT64 prefix (64:ff9b:1::/48)
			return true
		case ip[0] == 0x20 && ip[1] == 0x01 && ip[2] == 0 && ip[3] == 0:
			// Teredo (2001::/32)
			return true
		case ip[0] == 0x20 && ip[1] == 0x02 && IsForbiddenIPv4(net.IP{ip[2], ip[3], ip[4], ip[5]}):
			// 6to4 (2002:a.b.c.d::) carries an IPv4 address in bytes 2 to 5
			return true
		}
	}
	return false
}

// isZeroPrefix reports whether b is all zero.
func isZeroPrefix(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}

// IsForbiddenIPv4 holds the IPv4 ranges net.IP leaves to the caller:
// "this" network (0/8), the shared address space of carrier-grade NAT
// (100.64/10, where cloud providers also keep their metadata endpoints), the
// IETF protocol assignments and the documentation ranges, benchmarking (198.18/15)
// and the reserved last block (240/4, broadcast included). v4 is four bytes.
func IsForbiddenIPv4(v4 net.IP) bool {
	if len(v4) != 4 {
		if v4 = v4.To4(); v4 == nil {
			return true
		}
	}
	if v4.IsLoopback() || v4.IsPrivate() || v4.IsUnspecified() || v4.IsLinkLocalUnicast() || v4.IsMulticast() {
		return true
	}
	switch {
	case v4[0] == 0, // 0.0.0.0/8
		v4[0] == 100 && v4[1]&0xc0 == 64,                         // 100.64.0.0/10
		v4[0] == 192 && v4[1] == 0 && (v4[2] == 0 || v4[2] == 2), // 192.0.0.0/24, 192.0.2.0/24
		v4[0] == 198 && (v4[1] == 18 || v4[1] == 19),             // 198.18.0.0/15
		v4[0] == 198 && v4[1] == 51 && v4[2] == 100,              // 198.51.100.0/24
		v4[0] == 203 && v4[1] == 0 && v4[2] == 113,               // 203.0.113.0/24
		v4[0] >= 240: // 240.0.0.0/4
		return true
	}
	return false
}

// DialControl returns a net.Dialer control hook that rejects dials to
// blocked IP ranges after DNS resolution, which also defeats DNS rebinding and
// applies to every redirect the client follows.
func DialControl(allowPrivate bool) func(ctx context.Context, network, address string, c syscall.RawConn) error {
	return func(ctx context.Context, network, address string, _ syscall.RawConn) error {
		if allowPrivate {
			return nil
		}
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return fmt.Errorf("remote upload: refusing malformed dial address %q: %w", address, err)
		}
		ip := net.ParseIP(host)
		if ip == nil {
			return fmt.Errorf("remote upload: refusing dial to unresolved address %q", address)
		}
		if IsForbiddenIP(ip) {
			return fmt.Errorf("remote upload: refusing dial to disallowed address %q", address)
		}
		return nil
	}
}

// NewClient builds a dedicated client for remote uploads. Its
// transport dials through a dialer that refuses blocked addresses at connect
// time; redirects are limited and revalidated.
func NewClient(allowPrivate bool) *http.Client {
	dialer := &net.Dialer{
		Timeout:        30 * time.Second,
		KeepAlive:      30 * time.Second,
		ControlContext: DialControl(allowPrivate),
	}
	transport := &http.Transport{
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          10,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("stopped after %d redirects", maxRedirects)
			}
			if err := ValidateURLSyntax(req.URL); err != nil {
				return err
			}
			return nil
		},
	}
}

// Fetch performs the outbound GET. The caller owns resp.Body.
func Fetch(ctx context.Context, u *url.URL, client *http.Client) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		// A redirect-policy error can return a response whose body the client
		// has already closed; other transports may return one still open.
		if resp != nil && resp.Body != nil {
			resp.Body.Close()
		}
		return nil, err
	}
	return resp, nil
}
