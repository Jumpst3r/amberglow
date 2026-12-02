package rag

import "testing"

func TestParseBibtexJournal(t *testing.T) {
	raw := `@article{DBLP:journals/tbd/WangYBH24,
  author       = {Meng Wang and
                  Yanhao Yang and
                  David Bindel and
                  Kun He},
  title        = {Streaming Local Community Detection Through Approximate Conductance},
  journal      = {{IEEE} Trans. Big Data},
  volume       = {10},
  number       = {1},
  pages        = {12--22},
  year         = {2024},
  url          = {https://doi.org/10.1109/TBDATA.2023.3310251},
  doi          = {10.1109/TBDATA.2023.3310251},
  timestamp    = {Thu, 07 Aug 2025 10:37:31 +0200},
  biburl       = {https://dblp.org/rec/journals/tbd/WangYBH24.bib},
  bibsource    = {dblp computer science bibliography, https://dblp.org}
}`

	m := ParseBibtex(raw)

	if m.VenueType != "journal" {
		t.Errorf("VenueType = %q, want %q", m.VenueType, "journal")
	}
	if m.Venue != "IEEE Trans. Big Data" {
		t.Errorf("Venue = %q, want %q", m.Venue, "IEEE Trans. Big Data")
	}
	if m.PubYear != "2024" {
		t.Errorf("PubYear = %q, want %q", m.PubYear, "2024")
	}
	if m.Volume != "10" {
		t.Errorf("Volume = %q, want %q", m.Volume, "10")
	}
	if m.Number != "1" {
		t.Errorf("Number = %q, want %q", m.Number, "1")
	}
	if m.Pages != "12--22" {
		t.Errorf("Pages = %q, want %q", m.Pages, "12--22")
	}
	if m.DOI != "10.1109/TBDATA.2023.3310251" {
		t.Errorf("DOI = %q, want %q", m.DOI, "10.1109/TBDATA.2023.3310251")
	}
}

func TestParseBibtexConference(t *testing.T) {
	raw := `@inproceedings{DBLP:conf/uss/ConstableBCXXAK23,
  author       = {Scott Constable and
                  Jo Van Bulck and
                  Xiang Cheng and
                  Yuan Xiao and
                  Cedric Xing and
                  Ilya Alexandrovich and
                  Taesoo Kim and
                  Frank Piessens and
                  Mona Vij and
                  Mark Silberstein},
  editor       = {Joseph A. Calandrino and
                  Carmela Troncoso},
  title        = {AEX-Notify: Thwarting Precise Single-Stepping Attacks through Interrupt
                  Awareness for Intel {SGX} Enclaves},
  booktitle    = {32nd {USENIX} Security Symposium, {USENIX} Security 2023, Anaheim,
                  CA, USA, August 9-11, 2023},
  pages        = {4051--4068},
  publisher    = {{USENIX} Association},
  year         = {2023},
  url          = {https://www.usenix.org/conference/usenixsecurity23/presentation/constable},
  timestamp    = {Tue, 06 May 2025 07:48:40 +0200},
  biburl       = {https://dblp.org/rec/conf/uss/ConstableBCXXAK23.bib},
  bibsource    = {dblp computer science bibliography, https://dblp.org}
}`

	m := ParseBibtex(raw)

	if m.VenueType != "conference" {
		t.Errorf("VenueType = %q, want %q", m.VenueType, "conference")
	}
	if m.Venue != "32nd USENIX Security Symposium, USENIX Security 2023, Anaheim, CA, USA, August 9-11, 2023" {
		t.Errorf("Venue = %q", m.Venue)
	}
	if m.PubYear != "2023" {
		t.Errorf("PubYear = %q, want %q", m.PubYear, "2023")
	}
	if m.Pages != "4051--4068" {
		t.Errorf("Pages = %q, want %q", m.Pages, "4051--4068")
	}
	if m.Publisher != "USENIX Association" {
		t.Errorf("Publisher = %q, want %q", m.Publisher, "USENIX Association")
	}
}

func TestParseBibtexLatexEscapedDOI(t *testing.T) {
	raw := `@inproceedings{DBLP:conf/eccv/PerdochCM06,
  author       = {Michal Perdoch and
                  Ondrej Chum and
                  Jiri Matas},
  title        = {Efficient Representation of Local Geometry for Large Scale Object Retrieval},
  booktitle    = {ECCV},
  year         = {2009},
  doi          = {10.1007/978-3-540-30576-7\_17},
}`
	m := ParseBibtex(raw)
	if m.DOI != "10.1007/978-3-540-30576-7_17" {
		t.Errorf("DOI = %q, want %q", m.DOI, "10.1007/978-3-540-30576-7_17")
	}
}

func TestParseBibtexEmpty(t *testing.T) {
	m := ParseBibtex("")
	if m.VenueType != "" {
		t.Errorf("VenueType should be empty for empty input, got %q", m.VenueType)
	}
}

// mockBibtexResponse is a minimal valid bibtex entry returned by test servers.
