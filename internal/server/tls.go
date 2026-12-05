package server

import (
	"crypto/tls"
	"fmt"
	"slices"
)

// Post-quantum key exchange, in one place.
//
// Of everything a connection is built from, only the key exchange is at risk
// from a quantum computer. X25519 and the NIST curves rest on the discrete
// logarithm problem, which Shor's algorithm solves: someone who records
// today's traffic can decrypt it once such a machine exists. The rest of a
// TLS 1.3 connection already holds, because AES-GCM, ChaCha20-Poly1305 and
// SHA-2 lose only half their security bits to Grover's algorithm, which is
// still far past reach. So the key exchange is what changes:
//
//   - X25519MLKEM768, the hybrid the TLS working group standardized: the
//     classical X25519 combined with NIST's ML-KEM-768 (FIPS 203). The
//     connection stays secret unless both are broken, so it is safe today and
//     safe after. Current browsers, Go 1.24 and recent curl and OpenSSL offer
//     it.
//
// A TLS 1.2 connection has no post-quantum key exchange at all, which is why
// TLS 1.3 is the default minimum.
var (
	postQuantumCurve        = tls.X25519MLKEM768
	classicalFallbackCurves = []tls.CurveID{tls.X25519, tls.CurveP256}
)

// serverTLSConfig builds the TLS configuration of the https server.
//
// minVersion is "1.3" (the default) or "1.2". postQuantum is "prefer" (the
// default: the hybrid key exchange first, a classical one for clients that do
// not offer it) or "require" (clients without the hybrid are refused, so no
// connection can be recorded now and decrypted later).
func serverTLSConfig(minVersion, postQuantum string) (*tls.Config, error) {
	config := &tls.Config{
		MinVersion:       tls.VersionTLS13,
		CurvePreferences: append([]tls.CurveID{postQuantumCurve}, classicalFallbackCurves...),
	}

	switch minVersion {
	case "", "1.3":
	case "1.2":
		config.MinVersion = tls.VersionTLS12
	default:
		return nil, fmt.Errorf("invalid -tlsminversion %q: use 1.3 or 1.2", minVersion)
	}

	switch postQuantum {
	case "", "prefer":
	case "require":
		config.CurvePreferences = []tls.CurveID{postQuantumCurve}
	default:
		return nil, fmt.Errorf("invalid -tlspostquantum %q: use prefer or require", postQuantum)
	}

	return config, nil
}

// tlsDescription names the settings in the start-up log, so an operator can
// read what a server actually offers.
func tlsDescription(config *tls.Config) string {
	minimum := "TLS 1.3"
	if config.MinVersion == tls.VersionTLS12 {
		minimum = "TLS 1.2"
	}
	mode := "post-quantum key exchange (X25519MLKEM768) required"
	if slices.Contains(config.CurvePreferences, tls.X25519) {
		mode = "post-quantum key exchange (X25519MLKEM768) preferred"
	}
	return minimum + " or newer, " + mode
}
