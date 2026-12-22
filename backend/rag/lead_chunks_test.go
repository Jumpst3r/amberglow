package rag

import "testing"

func TestLeadChunksSkipsMetadataAndKeepsN(t *testing.T) {
	in := []*SearchResult{
		{DocID: "b", ChunkIndex: 1, SectionHeading: "1 Introduction"},
		{DocID: "a", ChunkIndex: 3, SectionHeading: "1 Introduction"},
		{DocID: "a", ChunkIndex: 0, SectionHeading: MetaHeading},
		{DocID: "a", ChunkIndex: 1, SectionHeading: "Abstract"},
		{DocID: "a", ChunkIndex: 2, SectionHeading: "Abstract"},
		{DocID: "b", ChunkIndex: 0, SectionHeading: "Abstract"},
		{DocID: "b", ChunkIndex: 2, SectionHeading: "1 Introduction"},
		{DocID: "b", ChunkIndex: 3, SectionHeading: "2 Background"},
	}
	got := leadChunks(in, 3)
	want := []struct {
		doc string
		idx int
	}{{"b", 0}, {"b", 1}, {"b", 2}, {"a", 1}, {"a", 2}, {"a", 3}}
	if len(got) != len(want) {
		t.Fatalf("got %d chunks, want %d", len(got), len(want))
	}
	for i, w := range want {
		if got[i].DocID != w.doc || got[i].ChunkIndex != w.idx {
			t.Errorf("chunk %d = %s:%d, want %s:%d", i, got[i].DocID, got[i].ChunkIndex, w.doc, w.idx)
		}
		if got[i].SectionHeading == MetaHeading {
			t.Errorf("chunk %d is the metadata chunk", i)
		}
	}
}
