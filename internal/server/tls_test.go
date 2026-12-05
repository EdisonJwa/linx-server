package server

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

func TestServerTLSConfig(t *testing.T) {
	postQuantumThenClassical := []tls.CurveID{tls.X25519MLKEM768, tls.X25519, tls.CurveP256}

	cases := []struct {
		name               string
		minVersion         string
		postQuantum        string
		wantMin            uint16
		wantCurves         []tls.CurveID
		wantError          bool
		wantTLSDescription string
	}{
		{name: "defaults", wantMin: tls.VersionTLS13, wantCurves: postQuantumThenClassical, wantTLSDescription: "TLS 1.3 or newer, post-quantum key exchange (X25519MLKEM768) preferred"},
		{name: "spelled out", minVersion: "1.3", postQuantum: "prefer", wantMin: tls.VersionTLS13, wantCurves: postQuantumThenClassical, wantTLSDescription: "TLS 1.3 or newer, post-quantum key exchange (X25519MLKEM768) preferred"},
		{name: "tls 1.2 allowed", minVersion: "1.2", wantMin: tls.VersionTLS12, wantCurves: postQuantumThenClassical, wantTLSDescription: "TLS 1.2 or newer, post-quantum key exchange (X25519MLKEM768) preferred"},
		{name: "post-quantum required", postQuantum: "require", wantMin: tls.VersionTLS13, wantCurves: []tls.CurveID{tls.X25519MLKEM768}, wantTLSDescription: "TLS 1.3 or newer, post-quantum key exchange (X25519MLKEM768) required"},
		{name: "tls 1.1 is refused", minVersion: "1.1", wantError: true},
		{name: "an unknown minimum is refused", minVersion: "newest", wantError: true},
		{name: "an unknown mode is refused", postQuantum: "maybe", wantError: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			config, err := serverTLSConfig(tc.minVersion, tc.postQuantum)
			if tc.wantError {
				if err == nil {
					t.Fatalf("serverTLSConfig(%q, %q) returned no error, want one", tc.minVersion, tc.postQuantum)
				}
				return
			}
			if err != nil {
				t.Fatalf("serverTLSConfig(%q, %q): %v", tc.minVersion, tc.postQuantum, err)
			}
			if config.MinVersion != tc.wantMin {
				t.Errorf("MinVersion = %#x, want %#x", config.MinVersion, tc.wantMin)
			}
			if !slices.Equal(config.CurvePreferences, tc.wantCurves) {
				t.Errorf("CurvePreferences = %v, want %v", config.CurvePreferences, tc.wantCurves)
			}
			if got := tlsDescription(config); got != tc.wantTLSDescription {
				t.Errorf("tlsDescription = %q, want %q", got, tc.wantTLSDescription)
			}
		})
	}
}

// startTLS serves an empty handler with the given server settings and returns
// its address and the certificate to trust.
func startTLS(t *testing.T, minVersion, postQuantum string) (string, *x509.Certificate) {
	t.Helper()

	serverConfig, err := serverTLSConfig(minVersion, postQuantum)
	if err != nil {
		t.Fatalf("serverTLSConfig: %v", err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.TLS = serverConfig
	srv.StartTLS()
	t.Cleanup(srv.Close)

	return srv.Listener.Addr().String(), srv.Certificate()
}

// handshake connects to addr as a client with the given key exchanges and
// version range, and reports what was negotiated.
func handshake(t *testing.T, addr string, cert *x509.Certificate, clientConfig *tls.Config) (tls.ConnectionState, error) {
	t.Helper()

	roots := x509.NewCertPool()
	roots.AddCert(cert)
	clientConfig.RootCAs = roots
	if clientConfig.ServerName == "" {
		clientConfig.ServerName = "example.com" // the name httptest's certificate carries
	}

	dialer := &net.Dialer{Timeout: 5 * time.Second}
	conn, err := tls.DialWithDialer(dialer, "tcp", addr, clientConfig)
	if err != nil {
		return tls.ConnectionState{}, err
	}
	defer conn.Close()
	return conn.ConnectionState(), nil
}

func TestTLSNegotiatesHybridPostQuantumFirst(t *testing.T) {
	addr, cert := startTLS(t, "", "")

	cases := []struct {
		name       string
		client     *tls.Config
		wantCurve  tls.CurveID
		wantDenied bool
	}{
		{
			name:      "a client with the hybrid gets the hybrid",
			client:    &tls.Config{CurvePreferences: []tls.CurveID{tls.X25519MLKEM768, tls.X25519}},
			wantCurve: tls.X25519MLKEM768,
		},
		{
			name:      "a client with a classical exchange still connects",
			client:    &tls.Config{CurvePreferences: []tls.CurveID{tls.X25519}},
			wantCurve: tls.X25519,
		},
		{
			name:       "a TLS 1.2 client is refused",
			client:     &tls.Config{MaxVersion: tls.VersionTLS12},
			wantDenied: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state, err := handshake(t, addr, cert, tc.client)
			if tc.wantDenied {
				if err == nil {
					t.Fatalf("the client connected with %s, want the handshake refused", tls.VersionName(state.Version))
				}
				return
			}
			if err != nil {
				t.Fatalf("handshake: %v", err)
			}
			if state.Version != tls.VersionTLS13 {
				t.Errorf("negotiated %s, want TLS 1.3", tls.VersionName(state.Version))
			}
			if state.CurveID != tc.wantCurve {
				t.Errorf("key exchange = %d, want %d", state.CurveID, tc.wantCurve)
			}
		})
	}
}

func TestTLSRequireRefusesClassicalClients(t *testing.T) {
	addr, cert := startTLS(t, "", "require")

	state, err := handshake(t, addr, cert, &tls.Config{CurvePreferences: []tls.CurveID{tls.X25519}})
	if err == nil {
		t.Fatalf("a classical-only client connected under -tlspostquantum=require (key exchange %d)", state.CurveID)
	}
	if state.Version != 0 || state.CurveID != 0 {
		t.Errorf("a refused handshake still reports %s with key exchange %d", tls.VersionName(state.Version), state.CurveID)
	}

	state, err = handshake(t, addr, cert, &tls.Config{CurvePreferences: []tls.CurveID{tls.X25519MLKEM768, tls.X25519}})
	if err != nil {
		t.Fatalf("a post-quantum client was refused under -tlspostquantum=require: %v", err)
	}
	if state.CurveID != tls.X25519MLKEM768 {
		t.Errorf("key exchange = %d, want the hybrid %d", state.CurveID, tls.X25519MLKEM768)
	}
}

// With 1.2 allowed a 1.2 client connects, on a classical key exchange: there
// is no post-quantum exchange in TLS 1.2, which is what the operator accepted.
func TestTLS12AllowedIsNotPostQuantum(t *testing.T) {
	addr, cert := startTLS(t, "1.2", "")

	state, err := handshake(t, addr, cert, &tls.Config{MaxVersion: tls.VersionTLS12, CurvePreferences: []tls.CurveID{tls.X25519}})
	if err != nil {
		t.Fatalf("a TLS 1.2 client was refused with -tlsminversion=1.2: %v", err)
	}
	if state.Version != tls.VersionTLS12 {
		t.Errorf("negotiated %s, want TLS 1.2", tls.VersionName(state.Version))
	}
	if state.CurveID != tls.X25519 {
		t.Errorf("key exchange = %d, want X25519", state.CurveID)
	}
}

// A server that requires post-quantum exchanges refuses a TLS 1.2 client even
// when 1.2 is allowed: a 1.2 connection could not satisfy the requirement.
func TestTLSRequireRefusesTLS12(t *testing.T) {
	addr, cert := startTLS(t, "1.2", "require")

	_, err := handshake(t, addr, cert, &tls.Config{MaxVersion: tls.VersionTLS12})
	if err == nil {
		t.Fatal("a TLS 1.2 client connected under -tlspostquantum=require")
	}
}
