package middleware

import (
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/logging"
)

// Origin authentication: proof that a request came through our Cloudflare
// zone, not merely through Cloudflare.
//
// The ingress IP restriction admits Cloudflare's address ranges, which every
// Cloudflare customer shares, so anyone can reach this origin through a Worker
// of their own and skip our zone's WAF, bot and rate rules. Per-hostname
// Authenticated Origin Pulls closes that: Cloudflare presents a client
// certificate that only our zone holds (issued by Terraform, see
// infra/modules/app_env/origin_auth.tf) when it connects to the origin for
// our API hostname.
//
// Azure Container Apps' ingress asks for that certificate but does not
// validate it: with clientCertificateMode "require" any certificate at all
// completes the handshake, self-signed included, and the one presented is
// forwarded in X-Forwarded-Client-Cert. So the check lives here: the
// forwarded certificate must be byte-for-byte one of the certificates we
// issued (pinned by SHA-256 of its DER encoding, computed here rather than
// taken from the header's own Hash field).
//
// The header must hold exactly one element. Whether the ingress replaces or
// appends to a client-supplied X-Forwarded-Client-Cert, a forged one then
// shows up as a second element and the request is refused, without relying on
// which end the ingress puts its own element.
//
// Modes (ORIGIN_MTLS_MODE):
//
//	off      no check (local development, docker-compose, the self-hosted VM)
//	report   check and log failures, but serve the request: for rollout, while
//	         the ingress only "accept"s a certificate and Cloudflare's is still
//	         being deployed
//	enforce  refuse with 403 any request without our certificate
//
// Enforce is only sound with the ingress on "require". On "accept" a client
// that presents no certificate may have its own X-Forwarded-Client-Cert passed
// through untouched, and the pinned certificate is not a secret.

// OriginClientCertHeader is the header Azure Container Apps' ingress forwards
// the client certificate in.
const OriginClientCertHeader = "X-Forwarded-Client-Cert"

// originAuthExemptPath is the one path served without a client certificate,
// and only to a request that carries no forwarded certificate at all. ACA's
// liveness and readiness probes connect to the container directly, never
// through the ingress, so they cannot present one. Anything that does come
// through the ingress on "require" always carries a forwarded certificate and
// is checked like every other request.
const originAuthExemptPath = "/healthz"

// OriginAuthMode is how OriginAuth treats a request without our certificate.
type OriginAuthMode string

const (
	OriginAuthOff     OriginAuthMode = "off"
	OriginAuthReport  OriginAuthMode = "report"
	OriginAuthEnforce OriginAuthMode = "enforce"
)

// OriginAuthConfig is the parsed ORIGIN_MTLS_* configuration.
type OriginAuthConfig struct {
	Mode OriginAuthMode
	// Pins are the SHA-256 digests of the DER encodings of the accepted
	// client certificates. More than one is accepted so a certificate can be
	// rotated without a window in which Cloudflare presents one the backend
	// does not yet know.
	Pins [][sha256.Size]byte
	// Expiry is the earliest NotAfter among the accepted certificates.
	Expiry time.Time
}

// OriginAuthConfigFromEnv reads ORIGIN_MTLS_MODE (default "off") and
// ORIGIN_MTLS_CERTS (one or more concatenated PEM certificates).
func OriginAuthConfigFromEnv() (OriginAuthConfig, error) {
	return ParseOriginAuthConfig(os.Getenv("ORIGIN_MTLS_MODE"), os.Getenv("ORIGIN_MTLS_CERTS"))
}

// ParseOriginAuthConfig validates a mode and a PEM bundle of accepted client
// certificates. A mode other than "off" without at least one certificate is
// an error: failing at startup beats refusing (or waving through) every
// request.
func ParseOriginAuthConfig(mode, certsPEM string) (OriginAuthConfig, error) {
	cfg := OriginAuthConfig{Mode: OriginAuthMode(strings.ToLower(strings.TrimSpace(mode)))}
	if cfg.Mode == "" {
		cfg.Mode = OriginAuthOff
	}
	switch cfg.Mode {
	case OriginAuthOff:
		return cfg, nil
	case OriginAuthReport, OriginAuthEnforce:
	default:
		return cfg, fmt.Errorf("ORIGIN_MTLS_MODE %q: want off, report or enforce", mode)
	}

	rest := []byte(certsPEM)
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return cfg, fmt.Errorf("ORIGIN_MTLS_CERTS: %w", err)
		}
		cfg.Pins = append(cfg.Pins, sha256.Sum256(cert.Raw))
		if cfg.Expiry.IsZero() || cert.NotAfter.Before(cfg.Expiry) {
			cfg.Expiry = cert.NotAfter
		}
	}
	if len(cfg.Pins) == 0 {
		return cfg, fmt.Errorf("ORIGIN_MTLS_MODE is %s but ORIGIN_MTLS_CERTS holds no certificate", cfg.Mode)
	}
	return cfg, nil
}

// OriginAuth returns the middleware for cfg. Register it before anything
// else that answers requests (CORS preflights included).
func OriginAuth(cfg OriginAuthConfig) gin.HandlerFunc {
	if cfg.Mode == OriginAuthOff {
		return func(c *gin.Context) { c.Next() }
	}
	if left := time.Until(cfg.Expiry); left < 60*24*time.Hour {
		logging.Errorf("origin auth: a pinned client certificate expires on %s; rotate it (see infra/modules/app_env/origin_auth.tf)", cfg.Expiry.Format(time.DateOnly))
	}
	return func(c *gin.Context) {
		values := c.Request.Header.Values(OriginClientCertHeader)
		if len(values) == 0 && c.Request.URL.Path == originAuthExemptPath {
			c.Next()
			return
		}
		err := verifyForwardedClientCert(values, cfg.Pins)
		if err == nil {
			c.Next()
			return
		}
		if cfg.Mode == OriginAuthReport {
			logging.Ctx(c.Request.Context()).Warnf("origin auth (report only): %s %s would be refused: %v", c.Request.Method, c.Request.URL.Path, err)
			c.Next()
			return
		}
		logging.Ctx(c.Request.Context()).Warnf("origin auth: refused %s %s: %v", c.Request.Method, c.Request.URL.Path, err)
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "forbidden"})
	}
}

var (
	errNoClientCert     = errors.New("no forwarded client certificate")
	errManyClientCerts  = errors.New("more than one forwarded client certificate")
	errUnpinnedCert     = errors.New("client certificate is not the zone's origin-pull certificate")
	errMalformedXFCCert = errors.New("malformed forwarded client certificate")
)

// verifyForwardedClientCert checks that the X-Forwarded-Client-Cert header
// lines in values hold exactly one element, whose Cert is pinned.
func verifyForwardedClientCert(values []string, pins [][sha256.Size]byte) error {
	var elements []map[string]string
	for _, v := range values {
		els, err := parseXFCC(v)
		if err != nil {
			return err
		}
		elements = append(elements, els...)
	}
	switch {
	case len(elements) == 0:
		return errNoClientCert
	case len(elements) > 1:
		return errManyClientCerts
	}
	raw, ok := elements[0]["cert"]
	if !ok || raw == "" {
		return errNoClientCert
	}
	der, err := decodeXFCCCert(raw)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(der)
	for _, pin := range pins {
		if subtle.ConstantTimeCompare(sum[:], pin[:]) == 1 {
			return nil
		}
	}
	return errUnpinnedCert
}

// parseXFCC splits one X-Forwarded-Client-Cert header line into elements
// (comma-separated), each a set of key=value pairs (semicolon-separated) with
// lower-cased keys. Values may be double-quoted, in which case commas and
// semicolons inside them are literal and \" and \\ are escapes. This is the
// format Envoy defines, which Container Apps' ingress produces:
//
//	Hash=<sha256>;Cert="-----BEGIN CERTIFICATE-----...";Chain="..."
//
// An empty element (as left by a trailing ";" or ",") is skipped.
func parseXFCC(header string) ([]map[string]string, error) {
	var (
		elements []map[string]string
		cur      = map[string]string{}
		key, val strings.Builder
		inKey    = true
		quoted   bool
		escaped  bool
	)
	flushPair := func() error {
		k := strings.ToLower(strings.TrimSpace(key.String()))
		v := val.String()
		if !quoted {
			v = strings.TrimSpace(v)
		}
		key.Reset()
		val.Reset()
		inKey = true
		if k == "" {
			if strings.TrimSpace(v) != "" {
				return errMalformedXFCCert
			}
			return nil
		}
		if _, dup := cur[k]; dup {
			return errMalformedXFCCert
		}
		cur[k] = v
		return nil
	}
	flushElement := func() {
		if len(cur) > 0 {
			elements = append(elements, cur)
		}
		cur = map[string]string{}
	}

	inQuotes := false
	for i := 0; i < len(header); i++ {
		ch := header[i]
		if inQuotes {
			switch {
			case escaped:
				val.WriteByte(ch)
				escaped = false
			case ch == '\\':
				escaped = true
			case ch == '"':
				inQuotes = false
			default:
				val.WriteByte(ch)
			}
			continue
		}
		switch {
		case ch == '=' && inKey:
			inKey = false
			quoted = false
		case ch == '"' && !inKey && strings.TrimSpace(val.String()) == "" && !quoted:
			inQuotes = true
			quoted = true
			val.Reset()
		case ch == ';':
			if err := flushPair(); err != nil {
				return nil, err
			}
			quoted = false
		case ch == ',':
			if err := flushPair(); err != nil {
				return nil, err
			}
			quoted = false
			flushElement()
		case inKey:
			key.WriteByte(ch)
		default:
			if quoted {
				// Text after a closing quote, before the next separator.
				if ch != ' ' && ch != '\t' {
					return nil, errMalformedXFCCert
				}
				continue
			}
			val.WriteByte(ch)
		}
	}
	if inQuotes {
		return nil, errMalformedXFCCert
	}
	if err := flushPair(); err != nil {
		return nil, err
	}
	flushElement()
	return elements, nil
}

// decodeXFCCCert turns a forwarded Cert value into DER. Envoy URL-encodes the
// PEM; Container Apps' documentation shows it on one line without newlines.
// Both reduce to the base64 between the PEM markers, so that is what is
// decoded, and the result must parse as a single X.509 certificate.
func decodeXFCCCert(raw string) ([]byte, error) {
	s := raw
	if strings.Contains(s, "%") {
		// PathUnescape, not QueryUnescape: base64 uses '+', which must
		// survive.
		u, err := url.PathUnescape(s)
		if err != nil {
			return nil, errMalformedXFCCert
		}
		s = u
	}
	const begin, end = "-----BEGIN CERTIFICATE-----", "-----END CERTIFICATE-----"
	if i := strings.Index(s, begin); i >= 0 {
		s = s[i+len(begin):]
		j := strings.Index(s, end)
		if j < 0 {
			return nil, errMalformedXFCCert
		}
		s = s[:j]
	}
	s = strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n':
			return -1
		}
		return r
	}, s)
	der, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, errMalformedXFCCert
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, errMalformedXFCCert
	}
	return cert.Raw, nil
}
