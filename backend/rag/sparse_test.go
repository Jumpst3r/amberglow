package rag

import (
	"testing"
)

// TestTextToSparseVector_CompoundIdentifiers checks that compound ISA-style
// identifiers (e.g. CR0.PE, IA32_EFER.LME) are preserved as single tokens in
// addition to their component parts.
func TestTextToSparseVector_CompoundIdentifiers(t *testing.T) {
	tests := []struct {
		name       string
		text       string
		wantTokens []string // tokens that MUST appear (by hash presence)
		desc       string
	}{
		{
			name:       "dot-separated register field",
			text:       "The CR0.PE bit enables protected mode.",
			wantTokens: []string{"CR0.PE", "cr0", "pe"},
			desc:       "compound identifier CR0.PE and its parts must all be present",
		},
		{
			name:       "underscore+dot MSR name",
			text:       "IA32_EFER.LME controls long-mode enable.",
			wantTokens: []string{"IA32_EFER.LME", "ia32", "efer", "lme"},
			desc:       "compound identifier IA32_EFER.LME and its parts must all be present",
		},
		{
			name:       "CPUID leaf colon notation",
			text:       "CPUID.07H.00H:EBX.SGX indicates SGX support.",
			wantTokens: []string{"CPUID.07H.00H:EBX.SGX"},
			desc:       "CPUID leaf:register compound token must be present",
		},
		{
			name:       "simple underscore identifier",
			text:       "The num_query_variants parameter controls fan-out.",
			wantTokens: []string{"num_query_variants", "num", "query", "variants"},
			desc:       "underscore-separated identifier and its parts must all be present",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			indices, values := TextToSparseVector(tt.text)
			if len(indices) == 0 {
				t.Fatalf("TextToSparseVector returned empty vector for %q", tt.text)
			}
			if len(indices) != len(values) {
				t.Fatalf("indices and values length mismatch: %d vs %d", len(indices), len(values))
			}

			// Build a set of present hashes.
			present := make(map[uint32]bool, len(indices))
			for _, idx := range indices {
				present[idx] = true
			}

			for _, tok := range tt.wantTokens {
				h1, h2 := hashToken(tok)
				if !present[h1] || !present[h2] {
					t.Errorf("%s: token %q (hashes %d,%d) not found in sparse vector", tt.desc, tok, h1, h2)
				}
			}
		})
	}
}

// TestTextToSparseVector_StopWordsFiltered verifies that common stop words are
// excluded from the sparse vector.
func TestTextToSparseVector_StopWordsFiltered(t *testing.T) {
	indices, _ := TextToSparseVector("the and is with of to")
	// All tokens are stop words; the vector should be empty.
	if len(indices) != 0 {
		t.Errorf("expected empty vector for all-stop-word input, got %d tokens", len(indices))
	}
}

// TestTextToSparseVector_Deterministic verifies that the same input always
// produces the same indices and values (sorted output is stable).
func TestTextToSparseVector_Deterministic(t *testing.T) {
	text := "attention mechanism transformer scaled dot-product"
	idx1, val1 := TextToSparseVector(text)
	idx2, val2 := TextToSparseVector(text)
	if len(idx1) != len(idx2) {
		t.Fatalf("non-deterministic length: %d vs %d", len(idx1), len(idx2))
	}
	for i := range idx1 {
		if idx1[i] != idx2[i] || val1[i] != val2[i] {
			t.Errorf("non-deterministic at position %d: (%d,%.4f) vs (%d,%.4f)",
				i, idx1[i], val1[i], idx2[i], val2[i])
		}
	}
}

// TestTextToSparseVector_Empty verifies that empty or whitespace-only input
// returns nil slices without panicking.
func TestTextToSparseVector_Empty(t *testing.T) {
	idx, val := TextToSparseVector("")
	if idx != nil || val != nil {
		t.Errorf("expected nil slices for empty input, got len(idx)=%d len(val)=%d", len(idx), len(val))
	}
	idx2, val2 := TextToSparseVector("   ")
	if idx2 != nil || val2 != nil {
		t.Errorf("expected nil slices for whitespace input, got len(idx)=%d len(val)=%d", len(idx2), len(val2))
	}
}
