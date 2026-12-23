// pdfchunk is a development CLI for inspecting the PDF ingestion pipeline.
// It runs one PDF through each stage and prints the result as JSON to stdout.
//
// Usage:
//
//	pdfchunk [--stage <stage>] <pdf-path>
//
// Stages:
//
//	raw      — pdftotext stdout (plain text, pages separated by \f)
//	pages    — per-page text from the layout extractor
//	items    — []DocItem after paragraph extraction and heading detection
//	abstract — the abstract ExtractAbstract recovers from those items
//	chunks   — []Chunk after RecursiveChunk (default)
//	figures  — the figures and tables found, their images written to --out
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Jumpst3r/amberglow/backend/parserexec"
	"github.com/Jumpst3r/amberglow/backend/rag"
)

func main() {
	stage := flag.String("stage", "chunks", "pipeline stage to print: raw | items | abstract | chunks | figures")
	outDir := flag.String("out", ".", "directory for the images of --stage figures")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: pdfchunk [--stage raw|items|abstract|chunks|figures] <pdf-path>\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(1)
	}
	path := flag.Arg(0)

	switch *stage {
	case "raw":
		printRaw(path)
	case "pages":
		printPages(path)
	case "items":
		printItems(path)
	case "abstract":
		printAbstract(path)
	case "chunks":
		printChunks(path)
	case "figures":
		figs, err := rag.WriteFiguresDebug(path, *outDir)
		fatal(err)
		printJSON(figs)
	default:
		fmt.Fprintf(os.Stderr, "unknown stage %q — want raw, items, abstract, chunks, or figures\n", *stage)
		os.Exit(1)
	}
}

func printPages(path string) {
	pages, err := rag.ExtractBboxPagesDebug(path)
	fatal(err)
	type pageOut struct {
		Page  int    `json:"page"`
		Chars int    `json:"chars"`
		Text  string `json:"text"`
	}
	out := make([]pageOut, len(pages))
	for i, p := range pages {
		out[i] = pageOut{Page: i + 1, Chars: len([]rune(p)), Text: p}
	}
	printJSON(out)
}

func printRaw(path string) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	out, err := parserexec.Output(ctx, "pdftotext", path, "-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	fmt.Print(string(out))
}

func printItems(path string) {
	items, _, meta, err := rag.ExtractFullTextWithMeta(path)
	fatal(err)
	items = prependMetaItem(items, meta)

	type itemOut struct {
		Page    int    `json:"page"`
		Heading string `json:"heading,omitempty"`
		Chars   int    `json:"chars"`
		Text    string `json:"text"`
	}
	out := make([]itemOut, len(items))
	for i, it := range items {
		out[i] = itemOut{
			Page:    it.Page,
			Heading: it.Heading,
			Chars:   len([]rune(it.Text)),
			Text:    it.Text,
		}
	}
	printJSON(out)
}

func printAbstract(path string) {
	items, _, meta, err := rag.ExtractFullTextWithMeta(path)
	fatal(err)
	items = prependMetaItem(items, meta)
	fmt.Println(rag.ExtractAbstract(items))
}

func printChunks(path string) {
	items, _, meta, err := rag.ExtractFullTextWithMeta(path)
	fatal(err)
	items = prependMetaItem(items, meta)

	chunks := rag.RecursiveChunk(items)

	type chunkOut struct {
		Index   int    `json:"index"`
		Page    int    `json:"page"`
		Heading string `json:"heading,omitempty"`
		Chars   int    `json:"chars"`
		Text    string `json:"text"`
	}
	out := make([]chunkOut, len(chunks))
	for i, c := range chunks {
		out[i] = chunkOut{
			Index:   i,
			Page:    c.Page,
			Heading: c.Heading,
			Chars:   len([]rune(c.Text)),
			Text:    c.Text,
		}
	}
	printJSON(out)
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		fmt.Fprintf(os.Stderr, "json encode: %v\n", err)
		os.Exit(1)
	}
}

// prependMetaItem returns items with a synthetic page-1 DocItem
// inserted at the front when meta is non-empty. The meta lines are
// joined with " | " so the entry survives downstream chunk-size
// budgeting as a single retrievable unit.
func prependMetaItem(items []rag.DocItem, meta []string) []rag.DocItem {
	if len(meta) == 0 {
		return items
	}
	text := strings.Join(meta, " | ")
	head := rag.DocItem{Text: text, Page: 1, Heading: rag.MetaHeading}
	return append([]rag.DocItem{head}, items...)
}

func fatal(err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}
