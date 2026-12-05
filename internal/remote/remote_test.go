package remote

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestValidateRemoteURL(t *testing.T) {
	cases := []struct {
		name         string
		raw          string
		allowPrivate bool
		wantOK       bool
	}{
		{"public http", "http://example.com/file", false, true},
		{"public https", "https://example.com/file", false, true},
		{"public with port", "http://example.com:8080/file", false, true},
		{"loopback literal", "http://127.0.0.1/file", false, false},
		{"loopback literal allowed", "http://127.0.0.1/file", true, true},
		{"rfc1918 10/8", "http://10.1.2.3/file", false, false},
		{"rfc1918 10/8 allowed", "http://10.1.2.3/file", true, true},
		{"rfc1918 172.16/12", "http://172.16.5.5/file", false, false},
		{"rfc1918 192.168/16", "http://192.168.0.1/file", false, false},
		{"link-local metadata", "http://169.254.169.254/latest/meta-data/", false, false},
		{"multicast", "http://224.0.0.1/file", false, false},
		{"unspecified", "http://0.0.0.0/file", false, false},
		{"ipv6 loopback", "http://[::1]/file", false, false},
		{"ipv4-mapped ipv6 loopback", "http://[::ffff:127.0.0.1]/file", false, false},
		{"ipv6 unique local", "http://[fc00::1]/file", false, false},
		{"ipv6 link-local", "http://[fe80::1]/file", false, false},
		{"non-http scheme", "ftp://example.com/file", false, false},
		{"file scheme", "file:///etc/passwd", false, false},
		{"missing host", "http:///file", false, false},
		{"relative", "/file", false, false},
		{"unparsable", "http://[::1", false, false},
		{"empty", "", false, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u, err := ValidateURL(tc.raw, tc.allowPrivate)
			if tc.wantOK {
				if err != nil {
					t.Fatalf("ValidateURL(%q) rejected a valid URL: %v", tc.raw, err)
				}
				if u == nil {
					t.Fatalf("ValidateURL(%q) returned a nil URL", tc.raw)
				}
				return
			}
			if err == nil {
				t.Fatalf("ValidateURL(%q) accepted a disallowed URL", tc.raw)
			}
		})
	}
}

func TestForbiddenRemoteIP(t *testing.T) {
	cases := []struct {
		ip     string
		forbid bool
	}{
		{"127.0.0.1", true},
		{"127.255.255.254", true},
		{"10.0.0.1", true},
		{"172.16.0.1", true},
		{"172.31.255.255", true},
		{"172.32.0.1", false},
		{"192.168.1.1", true},
		{"169.254.169.254", true},
		{"224.0.0.1", true},
		{"255.255.255.255", true},
		{"0.0.0.0", true},
		{"::", true},
		{"::1", true},
		{"::ffff:127.0.0.1", true},
		{"::ffff:169.254.169.254", true},
		{"fc00::1", true},
		{"fd12:3456::1", true},
		{"fe80::1", true},
		{"ff02::1", true},
		// blocks net.IP's own predicates let through
		{"100.64.0.1", true},         // the shared space of carrier-grade NAT
		{"100.127.255.254", true},    // its last address
		{"100.128.0.1", false},       // the first public address after it
		{"100.100.100.200", true},    // a cloud provider's metadata endpoint
		{"0.1.2.3", true},            // "this" network
		{"192.0.0.8", true},          // IETF protocol assignments
		{"192.0.2.1", true},          // documentation
		{"198.18.0.1", true},         // benchmarking
		{"198.51.100.1", true},       // documentation
		{"203.0.113.1", true},        // documentation
		{"240.0.0.1", true},          // reserved
		{"::127.0.0.1", true},        // IPv4-compatible loopback
		{"64:ff9b::127.0.0.1", true}, // NAT64 of a loopback address
		{"64:ff9b::808:808", false},  // NAT64 of a public address
		{"64:ff9b:1::1", true},       // the local-use NAT64 prefix
		{"2002:7f00:1::", true},      // 6to4 of a loopback address
		{"2002:808:808::", false},    // 6to4 of a public address
		{"2001::1", true},            // Teredo
		{"8.8.8.8", false},
		{"1.1.1.1", false},
		{"2606:4700:4700::1111", false},
	}

	for _, tc := range cases {
		ip := net.ParseIP(tc.ip)
		if ip == nil {
			t.Fatalf("could not parse test address %q", tc.ip)
		}
		if got := IsForbiddenIP(ip); got != tc.forbid {
			t.Errorf("IsForbiddenIP(%s) = %v, want %v", tc.ip, got, tc.forbid)
		}
	}

	if !IsForbiddenIP(nil) {
		t.Error("IsForbiddenIP(nil) = false, want true")
	}
}

func TestRemoteDialControl(t *testing.T) {
	cases := []struct {
		address string
		allow   bool
		wantErr bool
	}{
		{"127.0.0.1:80", false, true},
		{"[::1]:80", false, true},
		{"10.0.0.1:443", false, true},
		{"192.168.1.1:80", false, true},
		{"169.254.169.254:80", false, true},
		{"8.8.8.8:443", false, false},
		{"[2606:4700:4700::1111]:443", false, false},
		{"127.0.0.1:80", true, false},
		{"10.0.0.1:80", true, false},
		{"not-an-address", false, true},
	}

	for _, tc := range cases {
		err := DialControl(tc.allow)(context.Background(), "tcp", tc.address, nil)
		if tc.wantErr && err == nil {
			t.Errorf("DialControl(allow=%v)(%q) did not reject the address", tc.allow, tc.address)
		}
		if !tc.wantErr && err != nil {
			t.Errorf("DialControl(allow=%v)(%q) rejected a public address: %v", tc.allow, tc.address, err)
		}
	}
}

func TestRemoteClientRedirectChecks(t *testing.T) {
	client := NewClient(false)

	via := make([]*http.Request, maxRedirects)
	for i := range via {
		via[i] = httptest.NewRequest("GET", "http://example.com/", nil)
	}
	if err := client.CheckRedirect(httptest.NewRequest("GET", "http://example.com/next", nil), via); err == nil {
		t.Fatal("redirect limit was not enforced")
	}

	bad := httptest.NewRequest("GET", "ftp://example.com/file", nil)
	if err := client.CheckRedirect(bad, nil); err == nil {
		t.Fatal("non-http redirect target was not rejected")
	}
}
