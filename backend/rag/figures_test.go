package rag

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/blob"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/testdb"
)

func TestFigureRefKeys(t *testing.T) {
	for text, want := range map[string][]string{
		"see Fig. 3a and Table 2":                {"figure-3", "table-2"},
		"Explain figure 2, then Figure 2 again.": {"figure-2"},
		"Figures 1 and the appendix's Table A.1": {"figure-1", "table-a-1"},
		"Table IV compares them":                 {"table-iv"},
		"we figure 3 of them are stable":         {"figure-3"},
		"no reference to a tablet here":          nil,
	} {
		if got := FigureRefKeys(text); !reflect.DeepEqual(got, want) {
			t.Errorf("FigureRefKeys(%q) = %q, want %q", text, got, want)
		}
	}
}

// pdfPage is the content of one page of a test PDF.
type pdfPage struct{ b strings.Builder }

func (p *pdfPage) text(x, y float64, size int, s string) {
	s = strings.NewReplacer(`\`, `\\`, `(`, `\(`, `)`, `\)`).Replace(s)
	fmt.Fprintf(&p.b, "BT /F1 %d Tf %g %g Td (%s) Tj ET\n", size, x, y, s)
}

func (p *pdfPage) paragraph(y float64, lines ...string) {
	for i, l := range lines {
		p.text(72, y-float64(i)*12, 10, l)
	}
}

func (p *pdfPage) box(x, y, w, h float64) { fmt.Fprintf(&p.b, "1 w %g %g %g %g re S\n", x, y, w, h) }
func (p *pdfPage) line(x0, y0, x1, y1 float64) {
	fmt.Fprintf(&p.b, "1 w %g %g m %g %g l S\n", x0, y0, x1, y1)
}

// writePDF writes a Letter-size PDF of the pages and returns its path.
func writePDF(t *testing.T, pages ...*pdfPage) string {
	t.Helper()
	var objs []string
	var kids []string
	for i := range pages {
		kids = append(kids, fmt.Sprintf("%d 0 R", 4+2*i))
	}
	objs = append(objs,
		"<< /Type /Catalog /Pages 2 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(pages)),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	)
	for i, p := range pages {
		c := p.b.String()
		objs = append(objs,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>", 5+2*i),
			fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(c), c),
		)
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	path := filepath.Join(t.TempDir(), "paper.pdf")
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// figurePaper is a two-page paper with a drawing on its first page and a
// ruled table on its second.
func figurePaper(t *testing.T) string {
	t.Helper()
	for _, tool := range []string{"pdftotext", "pdftoppm"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
	p1 := &pdfPage{}
	p1.paragraph(720,
		"The sorter takes parcels from the belt and assigns each of them to a bin by its weight and",
		"its destination. The stages run in order, and each stage hands its parcels to the next one,",
		"as Figure 1 shows for a single belt. A parcel that no stage accepts is returned to the start.")
	p1.box(120, 520, 90, 60)
	p1.text(145, 547, 9, "Scale")
	p1.line(210, 550, 260, 550)
	p1.box(260, 520, 90, 60)
	p1.text(282, 547, 9, "Router")
	p1.line(350, 550, 400, 550)
	p1.box(400, 520, 90, 60)
	p1.text(432, 547, 9, "Bin")
	p1.text(200, 490, 9, "Figure 1: The stages of the parcel sorter.")
	p1.paragraph(440,
		"The scale is read twice, because a moving parcel gives a noisy reading the first time around.",
		"The router then looks the destination up in a table that the operator can change at any time.",
		"Nothing in this design depends on the number of bins, which was twelve in the pilot plant.")

	p2 := &pdfPage{}
	p2.paragraph(720,
		"We measured how many parcels per hour each layout sorts with one and with two belts running.",
		"Table 1 lists the averages over one week. The wide layout wins with either number of belts.")
	p2.text(200, 640, 9, "Table 1: Parcels per hour of each layout.")
	p2.line(150, 628, 460, 628)
	for i, row := range [][3]string{{"Layout", "One belt", "Two belts"}, {"Narrow", "410", "735"}, {"Wide", "520", "990"}} {
		y := 614 - float64(i)*16
		for j, cell := range row {
			p2.text(160+float64(j)*110, y, 9, cell)
		}
		if i == 0 {
			p2.line(150, y-5, 460, y-5)
		}
	}
	p2.line(150, 576, 460, 576)
	p2.paragraph(530,
		"The gain from the second belt is smaller than twofold, since both belts feed the same router.",
		"A second router would remove that limit, at the price of a second table for the operator.")
	return writePDF(t, p1, p2)
}

func TestExtractFigures(t *testing.T) {
	figs, err := ExtractFigures(context.Background(), figurePaper(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(figs) != 2 {
		t.Fatalf("found %d items, want a figure and a table: %+v", len(figs), figs)
	}
	fig, tab := figs[0], figs[1]
	if fig.Key != "figure-1" || fig.Kind != FigureKindFigure || fig.Label != "Figure 1" || fig.Page != 1 {
		t.Errorf("figure = %s %s %q page %d", fig.Key, fig.Kind, fig.Label, fig.Page)
	}
	if !strings.Contains(fig.Caption, "The stages of the parcel sorter.") {
		t.Errorf("figure caption = %q", fig.Caption)
	}
	if len(fig.Mentions) != 1 || !strings.Contains(fig.Mentions[0], "for a single belt") {
		t.Errorf("figure mentions = %q", fig.Mentions)
	}
	if tab.Key != "table-1" || tab.Kind != FigureKindTable || tab.Page != 2 {
		t.Errorf("table = %s %s page %d", tab.Key, tab.Kind, tab.Page)
	}
	rows := strings.Split(strings.TrimSpace(tab.Body), "\n")
	if len(rows) != 3 || strings.Join(strings.Fields(rows[2]), " ") != "Wide 520 990" {
		t.Errorf("table body = %q", tab.Body)
	}
	for _, f := range figs {
		img, _, err := image.Decode(bytes.NewReader(f.Image))
		if err != nil {
			t.Fatalf("%s: %v", f.Key, err)
		}
		if b := img.Bounds(); b.Dx() != f.Width || b.Dy() != f.Height {
			t.Errorf("%s: image is %dx%d, recorded %dx%d", f.Key, b.Dx(), b.Dy(), f.Width, f.Height)
		}
	}
	// The whole drawing (370 x 60 points) at 200 dpi, and none of the text
	// above or below it.
	if fig.Width < 1027 || fig.Width > 1300 || fig.Height < 166 || fig.Height > 320 {
		t.Errorf("figure image is %dx%d", fig.Width, fig.Height)
	}
}

// memFigures connects the queue to a scratch database and file store.
func memFigures(t *testing.T) *blob.DirStore {
	t.Helper()
	dsn := testdb.DSN(t)
	if db.DB == nil {
		if err := db.Connect(dsn); err != nil {
			t.Fatal(err)
		}
	}
	store, err := blob.NewDirStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(blob.SetStoreForTest(store))
	return store
}

func addFigureDoc(t *testing.T, id, pdf string) {
	t.Helper()
	t.Cleanup(func() { _, _ = db.DB.Exec(`DELETE FROM documents WHERE id = $1`, id) })
	if _, err := db.DB.Exec(`INSERT INTO documents (id, file_name, description, authors, user_id, user_name, pdf_blob_name)
		VALUES ($1, 'sorter.pdf', 'Sorting parcels', '', 'figures-worker-user', 'Test', $2)`, id, id+".pdf"); err != nil {
		t.Fatal(err)
	}
	if pdf == "" {
		return
	}
	f, err := os.Open(pdf)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := blob.UploadStream(id+".pdf", f); err != nil {
		t.Fatal(err)
	}
}

func hasBlob(name string) bool {
	n, err := blob.Size(name)
	return err == nil && n > 0
}

// A queued paper gets its rows and images, a copy of it gets both without
// reading the PDF again, and deleting a paper takes its images along.
func TestFigureQueue(t *testing.T) {
	memFigures(t)
	const id, copyID, badID = "bbbbbbbb-0004-0000-0000-000000000001", "bbbbbbbb-0004-0000-0000-000000000002", "bbbbbbbb-0004-0000-0000-000000000003"
	addFigureDoc(t, id, figurePaper(t))
	claim := func() bool {
		if !inflight.begin() {
			t.Fatal("worker is shutting down")
		}
		return runFigureClaim("test-figures")
	}

	queueFigures(id, id+".pdf")
	if !claim() {
		t.Fatal("no work found")
	}
	figs, err := db.ListDocumentFigures([]string{id})
	if err != nil {
		t.Fatal(err)
	}
	if len(figs) != 2 || figs[0].Key != "figure-1" || figs[1].Key != "table-1" || figs[1].Body == "" || len(figs[0].Mentions) != 1 {
		t.Fatalf("stored figures = %+v", figs)
	}
	for _, f := range figs {
		if !hasBlob(blob.FigureBlobName(id, f.Key)) {
			t.Errorf("no image stored for %s", f.Key)
		}
	}
	// Queued again at the same version, it is not read again.
	queueFigures(id, id+".pdf")
	if claim() {
		t.Error("a paper already read was read again")
	}

	addFigureDoc(t, copyID, "")
	if err := CloneDocFigures(context.Background(), id, copyID, copyID+".pdf"); err != nil {
		t.Fatal(err)
	}
	if figs, _ := db.ListDocumentFigures([]string{copyID}); len(figs) != 2 {
		t.Errorf("the copy has %d figures, want 2", len(figs))
	}
	if !hasBlob(blob.FigureBlobName(copyID, "table-1")) {
		t.Error("the copy has no image of its own")
	}
	if claim() {
		t.Error("the copy was queued although its figures were copied")
	}

	// A PDF that cannot be read is tried MaxFigureAttempts times, then failed.
	addFigureDoc(t, badID, "")
	queueFigures(badID, badID+".pdf")
	tries := 0
	for claim() {
		tries++
	}
	if tries != db.MaxFigureAttempts {
		t.Errorf("an unreadable paper was tried %d times, want %d", tries, db.MaxFigureAttempts)
	}

	if err := blob.DeletePrefix(context.Background(), blob.FigurePrefix(id)); err != nil {
		t.Fatal(err)
	}
	if hasBlob(blob.FigureBlobName(id, "figure-1")) || !hasBlob(blob.FigureBlobName(copyID, "figure-1")) {
		t.Error("deleting a paper's images removed the wrong ones")
	}
}
