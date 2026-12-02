package middleware

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func newTestCertPEM(t *testing.T, cn string) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(365 * 24 * time.Hour),
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// envoyXFCC renders certPEM the way Envoy does: URL-encoded, quoted.
func envoyXFCC(certPEM string) string {
	return `Hash=deadbeef;Cert="` + url.PathEscape(certPEM) + `";Chain="` + url.PathEscape(certPEM) + `"`
}

// acaDocXFCC renders certPEM as Container Apps' documentation shows it: the
// PEM on one line, newlines dropped, quoted, trailing semicolon.
func acaDocXFCC(certPEM string) string {
	return `Hash=deadbeef;Cert="` + strings.ReplaceAll(certPEM, "\n", "") + `";`
}

func newOriginAuthRouter(t *testing.T, mode OriginAuthMode, pinned ...string) *gin.Engine {
	t.Helper()
	cfg, err := ParseOriginAuthConfig(string(mode), strings.Join(pinned, ""))
	if err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(OriginAuth(cfg))
	ok := func(c *gin.Context) { c.Status(http.StatusOK) }
	r.GET("/healthz", ok)
	r.GET("/api/thing", ok)
	r.OPTIONS("/api/thing", ok)
	return r
}

func doOriginAuth(r *gin.Engine, method, path string, xfcc ...string) int {
	req := httptest.NewRequest(method, path, nil)
	for _, v := range xfcc {
		req.Header.Add(OriginClientCertHeader, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w.Code
}

func TestOriginAuthEnforce(t *testing.T) {
	ours := newTestCertPEM(t, "origin-pull")
	theirs := newTestCertPEM(t, "someone-elses-worker")
	r := newOriginAuthRouter(t, OriginAuthEnforce, ours)

	cases := []struct {
		name string
		path string
		xfcc []string
		want int
	}{
		{"envoy format, pinned cert", "/api/thing", []string{envoyXFCC(ours)}, http.StatusOK},
		{"ACA doc format, pinned cert", "/api/thing", []string{acaDocXFCC(ours)}, http.StatusOK},
		{"raw PEM with newlines escaped as %0A only", "/api/thing", []string{`Cert="` + strings.ReplaceAll(ours, "\n", "%0A") + `"`}, http.StatusOK},
		{"unquoted base64 DER", "/api/thing", []string{"Cert=" + pemBody(t, ours)}, http.StatusOK},
		{"lower-case key", "/api/thing", []string{`cert="` + url.PathEscape(ours) + `"`}, http.StatusOK},

		{"no header", "/api/thing", nil, http.StatusForbidden},
		{"other certificate", "/api/thing", []string{envoyXFCC(theirs)}, http.StatusForbidden},
		{"hash only, no Cert", "/api/thing", []string{"Hash=deadbeef"}, http.StatusForbidden},
		{"garbage cert", "/api/thing", []string{`Cert="not a certificate"`}, http.StatusForbidden},
		{"unterminated quote", "/api/thing", []string{`Cert="` + url.PathEscape(ours)}, http.StatusForbidden},
		{"duplicate Cert key", "/api/thing", []string{envoyXFCC(ours) + `;Cert="x"`}, http.StatusForbidden},

		// A client-supplied header the ingress appended to, in either order:
		// a forger who knows our (non-secret) certificate gains nothing.
		{"forged ours then real theirs", "/api/thing", []string{envoyXFCC(ours) + "," + envoyXFCC(theirs)}, http.StatusForbidden},
		{"real theirs then forged ours", "/api/thing", []string{envoyXFCC(theirs) + "," + envoyXFCC(ours)}, http.StatusForbidden},
		{"two header lines", "/api/thing", []string{envoyXFCC(ours), envoyXFCC(ours)}, http.StatusForbidden},

		{"preflight without cert", "/api/thing", nil, http.StatusForbidden},

		// Probes bypass the ingress and carry no header; anything through
		// the ingress carries one and is checked.
		{"probe on /healthz", "/healthz", nil, http.StatusOK},
		{"/healthz with foreign cert", "/healthz", []string{envoyXFCC(theirs)}, http.StatusForbidden},
		{"only /healthz itself is exempt", "/healthz/x", nil, http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			method := http.MethodGet
			if strings.HasPrefix(tc.name, "preflight") {
				method = http.MethodOptions
			}
			if got := doOriginAuth(r, method, tc.path, tc.xfcc...); got != tc.want {
				t.Fatalf("status = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestOriginAuthRotationAcceptsEitherPin(t *testing.T) {
	oldCert, newCert := newTestCertPEM(t, "old"), newTestCertPEM(t, "new")
	r := newOriginAuthRouter(t, OriginAuthEnforce, oldCert, newCert)
	for _, c := range []string{oldCert, newCert} {
		if got := doOriginAuth(r, http.MethodGet, "/api/thing", envoyXFCC(c)); got != http.StatusOK {
			t.Fatalf("status = %d, want 200", got)
		}
	}
}

func TestOriginAuthReportServesEverything(t *testing.T) {
	r := newOriginAuthRouter(t, OriginAuthReport, newTestCertPEM(t, "origin-pull"))
	if got := doOriginAuth(r, http.MethodGet, "/api/thing"); got != http.StatusOK {
		t.Fatalf("status = %d, want 200", got)
	}
	if got := doOriginAuth(r, http.MethodGet, "/api/thing", envoyXFCC(newTestCertPEM(t, "x"))); got != http.StatusOK {
		t.Fatalf("status = %d, want 200", got)
	}
}

func TestOriginAuthOffIsDefault(t *testing.T) {
	cfg, err := ParseOriginAuthConfig("", "")
	if err != nil || cfg.Mode != OriginAuthOff {
		t.Fatalf("cfg = %+v, err = %v; want off", cfg, err)
	}
	r := newOriginAuthRouter(t, OriginAuthOff)
	if got := doOriginAuth(r, http.MethodGet, "/api/thing"); got != http.StatusOK {
		t.Fatalf("status = %d, want 200", got)
	}
}

func TestParseOriginAuthConfigErrors(t *testing.T) {
	if _, err := ParseOriginAuthConfig("enforce", ""); err == nil {
		t.Fatal("enforce without certificates: want error")
	}
	if _, err := ParseOriginAuthConfig("report", "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"); err == nil {
		t.Fatal("unparseable certificate: want error")
	}
	if _, err := ParseOriginAuthConfig("strict", newTestCertPEM(t, "x")); err == nil {
		t.Fatal("unknown mode: want error")
	}
	cfg, err := ParseOriginAuthConfig(" Enforce ", newTestCertPEM(t, "a")+newTestCertPEM(t, "b"))
	if err != nil || len(cfg.Pins) != 2 || cfg.Mode != OriginAuthEnforce {
		t.Fatalf("cfg = %+v, err = %v; want enforce with 2 pins", cfg, err)
	}
}

func pemBody(t *testing.T, certPEM string) string {
	t.Helper()
	block, _ := pem.Decode([]byte(certPEM))
	if block == nil {
		t.Fatal("bad test PEM")
	}
	return base64.StdEncoding.EncodeToString(block.Bytes)
}
