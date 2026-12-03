package rag

import (
	"testing"
	"unicode/utf8"
)

func TestChunkerLongParagraphs(t *testing.T) {
	// Long, dense paragraphs running across a page break under shared
	// headings: no chunk may exceed chunkMaxSize.
	items := []DocItem{
		{Page: 7, Heading: "3.1 Request Handling", Text: "The service reads each request from the queue and checks its fields before any work begins. Every worker keeps a small table of the buffers it holds, and releases each one when the request ends. When a request refers to memory outside its own region, the controller maps that page into a temporary window. Each window carries a reference count, so two requests that share a page do not map it twice. Regions are aligned to a fixed boundary and never overlap, which keeps the bookkeeping simple. A reserved area inside a region is skipped by the allocator and left for the firmware to use."},
		{Page: 7, Heading: "3.1 Request Handling", Text: "Every worker keeps a small table of the buffers it holds, and releases each one when the request ends. When a request refers to memory outside its own region, the controller maps that page into a temporary window. Each window carries a reference count, so two requests that share a page do not map it twice. Regions are aligned to a fixed boundary and never overlap, which keeps the bookkeeping simple. A reserved area inside a region is skipped by the allocator and left for the firmware to use. The service reads each request from the queue and checks its fields before any work begins. Every worker keeps a small table of the buffers it holds, and releases each one when the request ends. When a request refers to memory outside its own region, the controller maps that page into a temporary window. Each window carries a reference count, so two requests that share a page do not map it twice."},
		{Page: 7, Heading: "3.1 Request Handling", Text: "When a request refers to memory outside its own region, the controller maps that page into a temporary window. Each window carries a reference count, so two requests that share a page do not map it twice. Regions are aligned to a fixed boundary and never overlap, which keeps the bookkeeping simple."},
		{Page: 8, Heading: "3.1 Request Handling", Text: "Each window carries a reference count, so two requests that share a page do not map it twice. Regions are aligned to a fixed boundary and never overlap, which keeps the bookkeeping simple. A reserved area inside a region is skipped by the allocator and left for the firmware to use. The service reads each request from the queue and checks its fields before any work begins. Every worker keeps a small table of the buffers it holds, and releases each one when the request ends. When a request refers to memory outside its own region, the controller maps that page into a temporary window."},
		{Page: 8, Heading: "3.2 Buffer Mapping", Text: "Regions are aligned to a fixed boundary and never overlap, which keeps the bookkeeping simple. A reserved area inside a region is skipped by the allocator and left for the firmware to use. The service reads each request from the queue and checks its fields before any work begins. Every worker keeps a small table of the buffers it holds, and releases each one when the request ends."},
		{Page: 8, Heading: "3.2 Buffer Mapping", Text: "A reserved area inside a region is skipped by the allocator and left for the firmware to use. The service reads each request from the queue and checks its fields before any work begins. Every worker keeps a small table of the buffers it holds, and releases each one when the request ends. When a request refers to memory outside its own region, the controller maps that page into a temporary window. Each window carries a reference count, so two requests that share a page do not map it twice. Regions are aligned to a fixed boundary and never overlap, which keeps the bookkeeping simple."},
		{Page: 8, Heading: "3.2 Buffer Mapping", Text: "The service reads each request from the queue and checks its fields before any work begins. Every worker keeps a small table of the buffers it holds, and releases each one when the request ends. When a request refers to memory outside its own region, the controller maps that page into a temporary window. Each window carries a reference count, so two requests that share a page do not map it twice. Regions are aligned to a fixed boundary and never overlap, which keeps the bookkeeping simple. A reserved area inside a region is skipped by the allocator and left for the firmware to use."},
		{Page: 8, Heading: "3.2 Buffer Mapping", Text: "Every worker keeps a small table of the buffers it holds, and releases each one when the request ends. When a request refers to memory outside its own region, the controller maps that page into a temporary window. Each window carries a reference count, so two requests that share a page do not map it twice. Regions are aligned to a fixed boundary and never overlap, which keeps the bookkeeping simple. A reserved area inside a region is skipped by the allocator and left for the firmware to use. The service reads each request from the queue and checks its fields before any work begins. Every worker keeps a small table of the buffers it holds, and releases each one when the request ends."},
		{Page: 8, Heading: "3.3 Memory Regions", Text: "When a request refers to memory outside its own region, the controller maps that page into a temporary window. Each window carries a reference count, so two requests that share a page do not map it twice. Regions are aligned to a fixed boundary and never overlap, which keeps the bookkeeping simple. A reserved area inside a region is skipped by the allocator and left for the firmware to use. The service reads each request from the queue and checks its fields before any work begins."},
		{Page: 8, Heading: "3.3 Memory Regions", Text: "Each window carries a reference count, so two requests that share a page do not map it twice. Regions are aligned to a fixed boundary and never overlap, which keeps the bookkeeping simple. A reserved area inside a region is skipped by the allocator and left for the firmware to use. The service reads each request from the queue and checks its fields before any work begins. Every worker keeps a small table of the buffers it holds, and releases each one when the request ends. When a request refers to memory outside its own region, the controller maps that page into a temporary window."},
	}

	chunks := RecursiveChunk(items)

	if len(chunks) == 0 {
		t.Fatalf("expected at least one chunk, got 0")
	}

	for i, c := range chunks {
		runes := utf8.RuneCountInString(c.Text)
		t.Logf("chunk %d: runes=%d page=%d heading=%q text=%.80s...",
			i, runes, c.Page, c.Heading, c.Text)

		if runes > chunkMaxSize {
			t.Errorf("chunk %d: %d runes exceeds chunkMaxSize %d", i, runes, chunkMaxSize)
		}
	}
}
