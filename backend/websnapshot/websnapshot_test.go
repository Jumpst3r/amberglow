package websnapshot

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Jumpst3r/amberglow/backend/parserexec"
)

func docText(doc *document) string {
	var b strings.Builder
	for _, bl := range doc.blocks {
		for _, r := range bl.runs {
			b.WriteString(r.text)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func mustExtract(t *testing.T, page, dir string) *document {
	t.Helper()
	doc, err := extract([]byte(page), dir, DefaultLimits)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	return doc
}

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 200, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const longText = "Fake base stations impersonate a legitimate cell to make phones attach to them. "

// The package must not be able to reach the network at all, through any of
// its dependencies: that is the first of the locks the package doc names.
func TestNoNetworkImports(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go tool not available")
	}
	out, err := exec.Command(goBin, "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	allowed := map[string]bool{"net/url": true, "net/netip": true}
	for _, dep := range strings.Fields(string(out)) {
		if allowed[dep] {
			continue
		}
		if dep == "net" || strings.HasPrefix(dep, "net/") || dep == "crypto/tls" ||
			strings.HasPrefix(dep, "golang.org/x/net/http") || strings.HasSuffix(dep, "/netegress") {
			t.Errorf("websnapshot depends on %s, which can open connections", dep)
		}
	}
}

func TestExtractKeepsArticleAndDropsChrome(t *testing.T) {
	page := `<!doctype html><html><head><title>Fake base stations</title>
<script>document.write("SCRIPT TEXT")</script><style>p{color:red}</style></head>
<body>
<div id="cookie-banner">We use cookies COOKIE TEXT</div>
<header>SITE MASTHEAD</header>
<nav>Home | About NAV TEXT</nav>
<article>
  <h1>Detecting fake base stations</h1>
  <p>` + strings.Repeat(longText, 8) + `</p>
  <p>Grüße aus Zürich, <b>bold words</b> and <code>code()</code>.</p>
  <ul><li>first point</li><li>second point</li></ul>
  <ol start="3"><li>third</li></ol>
  <p style="display: none">HIDDEN TEXT</p>
  <p hidden>ALSO HIDDEN</p>
  <form><input value="FORM TEXT"></form>
  <iframe src="https://example.com/">IFRAME TEXT</iframe>
  <noscript>NOSCRIPT TEXT</noscript>
  <pre>line one
    indented line</pre>
</article>
<aside>RELATED LINKS</aside>
<footer>FOOTER TEXT</footer>
</body></html>`
	doc := mustExtract(t, page, "")
	text := docText(doc)
	for _, want := range []string{"Detecting fake base stations", "Grüße aus Zürich", "bold words", "code()", "first point", "third", "    indented line"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	for _, unwanted := range []string{"SCRIPT TEXT", "COOKIE TEXT", "SITE MASTHEAD", "NAV TEXT", "HIDDEN TEXT", "ALSO HIDDEN", "FORM TEXT", "IFRAME TEXT", "NOSCRIPT TEXT", "RELATED LINKS", "FOOTER TEXT", "color:red"} {
		if strings.Contains(text, unwanted) {
			t.Errorf("kept %q:\n%s", unwanted, text)
		}
	}
	if doc.title != "Fake base stations" {
		t.Errorf("title %q", doc.title)
	}
	var markers []string
	for _, b := range doc.blocks {
		if b.kind == blockListItem {
			markers = append(markers, b.marker)
		}
	}
	if strings.Join(markers, " ") != "• • 3." {
		t.Errorf("list markers %q", markers)
	}
}

// References to anything outside the snapshot's own directory are dropped:
// remote URLs, protocol-relative ones, file: and absolute paths, and paths
// that climb out, however they are spelled.
func TestImagesOnlyFromInsideTheSnapshot(t *testing.T) {
	root := t.TempDir()
	snap := filepath.Join(root, "files", "12")
	if err := os.MkdirAll(filepath.Join(snap, "img"), 0o755); err != nil {
		t.Fatal(err)
	}
	pic := pngBytes(t, 64, 48)
	for _, p := range []string{filepath.Join(root, "secret.png"), filepath.Join(root, "files", "other.png"), filepath.Join(snap, "img", "ok.png")} {
		if err := os.WriteFile(p, pic, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(root, "secret.png"), filepath.Join(snap, "img", "link.png")); err != nil {
		t.Fatal(err)
	}
	refs := []string{
		"../../secret.png", "..%2F..%2Fsecret.png", "%2e%2e/%2e%2e/secret.png", "img/../../other.png",
		"/etc/passwd", root + "/secret.png", "file:///" + root + "/secret.png", `..\..\secret.png`,
		"http://127.0.0.1:1/x.png", "//169.254.169.254/latest", "img/link.png",
		"data:image/svg+xml;base64,PHN2Zz48L3N2Zz4=",
	}
	var page strings.Builder
	page.WriteString("<article><p>" + strings.Repeat(longText, 6) + "</p>")
	for _, r := range refs {
		page.WriteString(`<img src="` + r + `">`)
	}
	page.WriteString(`<img src="img/ok.png"></article>`)
	doc := mustExtract(t, page.String(), snap)
	if doc.images != 1 {
		t.Errorf("want only img/ok.png placed, got %d images", doc.images)
	}
}

func TestTotalPixelBudget(t *testing.T) {
	lim := DefaultLimits
	lim.MaxTotalPixels = 64 * 64 * 2
	src := `<img src="data:image/png;base64,` + base64.StdEncoding.EncodeToString(pngBytes(t, 64, 64)) + `">`
	doc, err := extract([]byte("<p>"+strings.Repeat(longText, 3)+"</p>"+strings.Repeat(src, 5)), "", lim)
	if err != nil {
		t.Fatal(err)
	}
	if doc.images != 2 {
		t.Errorf("want 2 images within the pixel budget, got %d", doc.images)
	}
}

func TestDataURIImage(t *testing.T) {
	src := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes(t, 40, 40))
	doc := mustExtract(t, `<p>`+strings.Repeat(longText, 3)+`</p><img src="`+src+`"><img src="data:image/png;base64,!!!!">`, "")
	if doc.images != 1 {
		t.Errorf("images %d", doc.images)
	}
}

// A PNG header can claim a canvas of billions of pixels in a few bytes. It is
// refused from the header, before anything is allocated for it.
func TestDecompressionBombRefusedFromHeader(t *testing.T) {
	var buf bytes.Buffer
	buf.WriteString("\x89PNG\r\n\x1a\n")
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], 60000)
	binary.BigEndian.PutUint32(ihdr[4:], 60000)
	ihdr[8], ihdr[9] = 8, 6
	chunk := func(typ string, data []byte) {
		_ = binary.Write(&buf, binary.BigEndian, uint32(len(data)))
		buf.WriteString(typ)
		buf.Write(data)
		_ = binary.Write(&buf, binary.BigEndian, crc32.ChecksumIEEE(append([]byte(typ), data...)))
	}
	chunk("IHDR", ihdr)
	chunk("IDAT", []byte{0x78, 0x9c, 0x03, 0x00, 0x00, 0x00, 0x00, 0x01})
	chunk("IEND", nil)
	start := time.Now()
	if pic := decodePicture(buf.Bytes(), DefaultLimits); pic != nil {
		t.Fatal("bomb decoded")
	}
	if time.Since(start) > time.Second {
		t.Error("refusing the bomb took too long")
	}
}

// Nesting is walked with an explicit stack; a page nested far deeper than any
// goroutine stack would allow is converted or refused, never a crash.
func TestDeepNesting(t *testing.T) {
	const depth = 200_000
	page := strings.Repeat("<div>", depth) + "deep text " + strings.Repeat(longText, 2) + strings.Repeat("</div>", depth)
	doc, err := extract([]byte(page), "", DefaultLimits)
	if err != nil {
		// x/net/html itself refuses more than 512 open elements; either
		// refusal is the right outcome, a crash is not.
		if !errors.Is(err, errTooManyNodes) && !strings.Contains(err.Error(), "open stack of elements") {
			t.Fatalf("extract: %v", err)
		}
		return
	}
	if !strings.Contains(docText(doc), "deep text") {
		t.Error("text lost")
	}
}

func TestTooManyNodesRefused(t *testing.T) {
	lim := DefaultLimits
	lim.MaxNodes = 1000
	if _, err := extract([]byte(strings.Repeat("<span>x</span>", 2000)), "", lim); !errors.Is(err, errTooManyNodes) {
		t.Errorf("want errTooManyNodes, got %v", err)
	}
}

func TestUnsupportedScriptRefused(t *testing.T) {
	page := "<p>" + strings.Repeat("基站检测系统的设计与实现。", 40) + "</p>"
	if _, err := extract([]byte(page), "", DefaultLimits); !errors.Is(err, ErrUnsupportedScript) {
		t.Errorf("want ErrUnsupportedScript, got %v", err)
	}
	// A few foreign words in a German page are fine.
	mixed := "<p>" + strings.Repeat("Mobilfunk-Basisstationen sind überall. ", 30) + "基站</p>"
	if _, err := extract([]byte(mixed), "", DefaultLimits); err != nil {
		t.Errorf("mixed page refused: %v", err)
	}
}

func TestEmptyPageRefused(t *testing.T) {
	if _, err := extract([]byte("<html><body><script>x()</script></body></html>"), "", DefaultLimits); !errors.Is(err, ErrNoContent) {
		t.Errorf("want ErrNoContent, got %v", err)
	}
}

func TestRenderedTextExtracts(t *testing.T) {
	pdftotext, err := exec.LookPath("pdftotext")
	if err != nil {
		t.Skip("pdftotext not installed")
	}
	dir := t.TempDir()
	page := `<title>T</title><article><h2>Überblick</h2><p>` + strings.Repeat(longText, 40) +
		`</p><p>Grüße aus Zürich – „Anführungszeichen“ and a very long token ` + strings.Repeat("abcdefghij", 30) + `</p>
<pre>func main() {
	fmt.Println("hi")
}</pre><p>Αλφα and Кириллица</p></article>`
	html := filepath.Join(dir, "page.html")
	if err := os.WriteFile(html, []byte(page), 0o644); err != nil {
		t.Fatal(err)
	}
	pdf, err := renderFile(html, dir, Header{Title: "Fake base stations", URL: "https://example.org/fbs", Saved: "2021-12-07 09:20:07"}, DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.pdf")
	if err := os.WriteFile(out, pdf, 0o644); err != nil {
		t.Fatal(err)
	}
	txt, err := exec.Command(pdftotext, "-enc", "UTF-8", out, "-").Output()
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(string(txt)), " ")
	for _, want := range []string{"Fake base stations", "https://example.org/fbs", "saved by Zotero on 2021-12-07", "Überblick", "Grüße aus Zürich", "„Anführungszeichen“", "fmt.Println(\"hi\")", "Αλφα", "Кириллица", "impersonate a legitimate cell"} {
		if !strings.Contains(text, want) {
			t.Errorf("pdftotext lost %q", want)
		}
	}
}

func TestPageLimitTruncates(t *testing.T) {
	lim := DefaultLimits
	lim.MaxPages = 2
	doc, err := extract([]byte("<article>"+strings.Repeat("<p>"+longText+"</p>", 400)+"</article>"), "", lim)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := render(doc, Header{}, lim); err != nil {
		t.Fatal(err)
	}
	if !doc.truncated {
		t.Error("not marked truncated")
	}
}

// End to end through the sandboxed child: a page that references a server in
// every way a page can produces a PDF, and the server hears nothing.
func TestConvertNeverContactsTheNetwork(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes(t, 40, 40))
	}))
	defer srv.Close()
	u := srv.URL
	host := strings.TrimPrefix(u, "http://")

	dir := filepath.Join(t.TempDir(), "files", "7")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	page := fmt.Sprintf(`<!doctype html><html><head>
<base href="%[1]s/">
<meta http-equiv="refresh" content="0; url=%[1]s/refresh">
<link rel="stylesheet" href="%[1]s/style.css">
<link rel="preload" href="%[1]s/preload">
<script src="%[1]s/script.js"></script>
<style>@import url("%[1]s/import.css"); body{background:url(%[1]s/bg.png)}</style>
</head><body>
<article><h1>Remote references</h1><p>%[3]s</p>
<img src="%[1]s/a.png"><img src="//%[2]s/b.png"><img src="c.png">
<img srcset="%[1]s/d.png 2x" src="data:image/gif;base64,R0lGODlhAQABAAAAACw=">
<picture><source srcset="%[1]s/e.png"><img src="%[1]s/f.png"></picture>
<video poster="%[1]s/poster.png" src="%[1]s/v.mp4"></video>
<iframe src="%[1]s/frame"></iframe><object data="%[1]s/obj"></object><embed src="%[1]s/embed">
<form action="%[1]s/form"><input type="image" src="%[1]s/input.png"></form>
<a href="%[1]s/link">a link</a>
<svg><image href="%[1]s/svg.png"/></svg>
<div style="background-image:url('%[1]s/inline.png')">styled</div>
</article></body></html>`, u, host, strings.Repeat(longText, 5))
	html := filepath.Join(dir, "page.html")
	if err := os.WriteFile(html, []byte(page), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Logf("sandbox: %s, rlimits: %v", parserexec.SandboxStatus(), parserexec.LimitsEnforced())
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pdf, cleanup, err := Convert(ctx, html, Header{Title: "Remote references", URL: u})
	defer cleanup()
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if err := checkPDF(pdf); err != nil {
		t.Fatal(err)
	}
	// Give any stray request time to land before counting.
	time.Sleep(200 * time.Millisecond)
	if n := hits.Load(); n != 0 {
		t.Errorf("the conversion made %d request(s) to the page's server", n)
	}
}

func TestConvertReportsUnsupportedScript(t *testing.T) {
	dir := t.TempDir()
	html := filepath.Join(dir, "page.html")
	if err := os.WriteFile(html, []byte("<p>"+strings.Repeat("基站检测系统的设计与实现。", 40)+"</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, cleanup, err := Convert(context.Background(), html, Header{})
	defer cleanup()
	if !errors.Is(err, ErrUnsupportedScript) {
		t.Errorf("want ErrUnsupportedScript, got %v", err)
	}
}

func TestConvertRefusesOversizeAndSymlink(t *testing.T) {
	dir := t.TempDir()
	html := filepath.Join(dir, "page.html")
	if err := os.WriteFile(html, []byte("<p>hello</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.html")
	if err := os.Symlink(html, link); err != nil {
		t.Fatal(err)
	}
	if _, cleanup, err := Convert(context.Background(), link, Header{}); err == nil {
		cleanup()
		t.Error("symlinked snapshot converted")
	}
	lim := DefaultLimits
	lim.MaxHTMLBytes = 4
	if _, cleanup, err := convert(context.Background(), html, Header{}, lim); err == nil {
		cleanup()
		t.Error("oversize snapshot converted")
	}
}
