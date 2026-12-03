package rag

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/signintech/gopdf"
)

func TestPageCounterCountsTagsAcrossWrites(t *testing.T) {
	out := `<doc><page width="1" height="1"><flow/></page><page width="1" height="1"></page><page width="1"></page></doc>`
	// Every split point, including ones that cut a tag in two.
	for size := 1; size <= len(out); size++ {
		var seen []int
		c := &pageCounter{onPage: func(n int) { seen = append(seen, n) }}
		for i := 0; i < len(out); i += size {
			end := i + size
			if end > len(out) {
				end = len(out)
			}
			c.Write([]byte(out[i:end]))
		}
		if c.pages != 3 {
			t.Fatalf("write size %d: counted %d pages, want 3", size, c.pages)
		}
		for i := 1; i < len(seen); i++ {
			if seen[i] <= seen[i-1] {
				t.Fatalf("write size %d: counts went %v", size, seen)
			}
		}
	}
}

func TestExtractReportsPagesAsTheyArrive(t *testing.T) {
	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("pdftotext not installed")
	}
	path := filepath.Join(t.TempDir(), "five.pdf")
	pdf := gopdf.GoPdf{}
	pdf.Start(gopdf.Config{PageSize: *gopdf.PageSizeA4})
	if err := pdf.AddTTFFont("noto", "../websnapshot/fonts/NotoSans-Regular.ttf"); err != nil {
		t.Fatal(err)
	}
	if err := pdf.SetFont("noto", "", 12); err != nil {
		t.Fatal(err)
	}
	const pages = 5
	for i := 0; i < pages; i++ {
		pdf.AddPage()
		// Different text on each page: a line repeated on every page is
		// stripped as a running header.
		words := []string{"alpha", "bravo", "charlie", "delta", "echo"}
		for line := 0; line < 6; line++ {
			pdf.SetXY(50, float64(200+line*20))
			pdf.Cell(nil, strings.Repeat(words[(i+line)%len(words)]+" signal measured on sample ", 2)+words[i])
		}
	}
	if err := pdf.WritePdf(path); err != nil {
		t.Fatal(err)
	}

	var seen []int
	if _, _, _, err := extractFullTextWithMeta(path, func(n int) { seen = append(seen, n) }); err != nil {
		t.Fatal(err)
	}
	if len(seen) == 0 || seen[len(seen)-1] != pages {
		t.Fatalf("page counts %v, want them to end at %d", seen, pages)
	}
}

func TestStageProgressOnlyForTheCurrentStage(t *testing.T) {
	row := db.JobRow{Type: JobType, ProgressCurrent: 40, ProgressTotal: 120, Message: "embedding:chunks"}
	got := stageProgressFromRow(row, StageEmbedding)
	if got == nil || got.Done != 40 || got.Total != 120 || got.Unit != "chunks" || got.Stage != StageEmbedding {
		t.Fatalf("got %+v", got)
	}
	// A count left from extraction is not the embedding stage's.
	row.Message = "extracting:pages"
	if got := stageProgressFromRow(row, StageEmbedding); got != nil {
		t.Fatalf("stale count read as current: %+v", got)
	}
	row.Message = ""
	if got := stageProgressFromRow(row, StageExtracting); got != nil {
		t.Fatalf("no count recorded, got %+v", got)
	}
}
