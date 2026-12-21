package conversation

import (
	"context"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/openalex"
)

// The library the matching tests run against: real bibliographic metadata,
// no abstracts or text.
var matchLibrary = []db.LibraryPaperKey{
	// Added from its PDF: no DOI, authors as the PDF gave them.
	{ID: "bn", Title: "Batch Normalization: Accelerating Deep Network Training by Reducing Internal Covariate Shift",
		Authors: "Sergey Ioffe, Christian Szegedy", PubYear: "2015", FileName: "batchnorm.pdf"},
	// Saved from arXiv by the extension: the id is in its address only.
	{ID: "adam", Title: "Adam: A Method for Stochastic Optimization", Authors: "Kingma, Diederik P. and Ba, Jimmy",
		PubYear: "2014", SourceURL: "https://arxiv.org/abs/1412.6980v9"},
	{ID: "resnet", DOI: "https://doi.org/10.1109/CVPR.2016.90", Title: "Deep Residual Learning for Image Recognition",
		Authors: "Kaiming He; Xiangyu Zhang; Shaoqing Ren; Jian Sun", PubYear: "2016"},
	{ID: "dl", Title: "Deep learning", Authors: "Yann LeCun, Yoshua Bengio, Geoffrey Hinton", PubYear: "2015"},
	// A title this short names too many works to match on.
	{ID: "short", Title: "Dropout", Authors: "Ann Example", PubYear: "2014"},
}

func TestLibraryIndexMatch(t *testing.T) {
	ix := newLibraryIndex(matchLibrary)
	cases := []struct {
		name                      string
		doi, title, authors, year string
		want                      string
	}{
		{"a DOI the library holds, in any case and with a resolver prefix", "10.1109/cvpr.2016.90", "", "", "", "resnet"},
		{"a paper with no DOI in the library, by its title and first author",
			"10.48550/arxiv.1502.03167", "Batch Normalization: Accelerating Deep Network Training by Reducing Internal Covariate Shift",
			"Sergey Ioffe; Christian Szegedy", "2015", "bn"},
		{"the same title with other punctuation and initials",
			"10.5555/icml.bn", "Batch normalization - accelerating deep network training by reducing internal covariate shift.",
			"S. Ioffe; C. Szegedy", "2015", "bn"},
		{"the same words in another order",
			"10.5555/icml.bn2", "Batch Normalization: Reducing Internal Covariate Shift by Accelerating Deep Network Training",
			"Sergey Ioffe", "", "bn"},
		{"an arXiv DOI against a library copy saved from arxiv.org", "10.48550/arXiv.1412.6980", "", "", "", "adam"},
		{"the arXiv copy's title, a year off the venue's", "10.5555/iclr.adam", "Adam: A method for stochastic optimization",
			"Diederik P. Kingma; Jimmy Ba", "2015", "adam"},
		{"the same title by someone else is another paper",
			"10.1/other", "Batch Normalization: Accelerating Deep Network Training by Reducing Internal Covariate Shift",
			"Jane Example", "2015", ""},
		{"the same title years apart is another paper",
			"10.1/later", "Batch Normalization: Accelerating Deep Network Training by Reducing Internal Covariate Shift",
			"Sergey Ioffe", "2021", ""},
		{"a generic title by its authors", "10.1038/nature14539", "Deep Learning", "Yann LeCun; Yoshua Bengio", "2015", "dl"},
		{"a generic title by others is another work", "10.5555/dlbook", "Deep Learning", "Ian Goodfellow", "2016", ""},
		{"a short title is not enough", "10.5555/dropout", "Dropout", "", "2014", ""},
		{"an unrelated paper", "10.1/x", "Attention Is All You Need", "Ashish Vaswani", "2017", ""},
	}
	for _, c := range cases {
		got, ok := ix.match(c.doi, c.title, c.authors, c.year)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%s: match = %q, %v; want %q", c.name, got, ok, c.want)
		}
	}
	if _, ok := (*libraryIndex)(nil).match("10.1/x", "Some long enough title here", "", ""); ok {
		t.Error("a nil index matches nothing")
	}
}

// The first copy listed (the user's own) keeps a key two copies share.
func TestLibraryIndexKeepsTheFirstCopy(t *testing.T) {
	ix := newLibraryIndex([]db.LibraryPaperKey{
		{ID: "own", DOI: "10.1/a", Title: "A Sufficiently Long Paper Title", Authors: "Ann Example"},
		{ID: "shared", DOI: "10.1/A", Title: "A Sufficiently Long Paper Title", Authors: "Ann Example"},
	})
	if id, _ := ix.match("10.1/a", "", "", ""); id != "own" {
		t.Errorf("by DOI: %q", id)
	}
	if id, _ := ix.match("10.9/b", "A sufficiently long paper title", "Ann Example", ""); id != "own" {
		t.Errorf("by title: %q", id)
	}
}

// Research no longer calls a paper the reader has "not in your library"
// because the library copy has no DOI (UI audit #26).
func TestResolveRecognisesLibraryPapersWithoutDOI(t *testing.T) {
	bn := openalex.WorkRef{DOI: "10.48550/arxiv.1502.03167",
		Title:   "Batch Normalization: Accelerating Deep Network Training by Reducing Internal Covariate Shift",
		Authors: "Sergey Ioffe; Christian Szegedy", PubYear: "2015"}
	// A citation list's entry may carry the DOI only: the enriched record's
	// title then decides.
	bare := openalex.WorkRef{DOI: "10.1109/cvpr.2016.90x"}
	oa := &fakeOpenAlex{
		hits: []openalex.SearchHit{{WorkRef: bn}, {WorkRef: bare}},
		works: map[string]openalex.Work{
			"10.1109/cvpr.2016.90x": {DOI: "10.1109/cvpr.2016.90x", Title: "Deep residual learning for image recognition",
				Authors: "Kaiming He; Xiangyu Zhang", PubYear: "2016", Abstract: syntheticAbstract("residual")},
		},
	}
	tools := &liveResearchTools{userID: "u", question: "q", oa: oa}
	tools.libraryOnce.Do(func() {})
	tools.library = newLibraryIndex(matchLibrary)

	find, err := tools.searchExternal(context.Background(), "q", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(find.inLibrary) != 2 || find.inLibrary[0] != "bn" || find.inLibrary[1] != "resnet" {
		t.Errorf("in library = %v, want [bn resnet]", find.inLibrary)
	}
	if len(find.sources) != 0 {
		t.Errorf("external = %+v, want none", find.sources)
	}
	for _, d := range oa.asked {
		if d == bn.DOI {
			t.Error("fetched an abstract for a paper the library holds")
		}
	}
}
