package conversation

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/rag"
)

const plainBody = "We evaluate the cache partitioning scheme on a 16-core machine and measure a 12% reduction in tail latency under contention."

func TestSourceRoleFromHeading(t *testing.T) {
	cases := []struct {
		heading string
		want    string
	}{
		// Related work: any numbering, any level, the deepest match wins.
		{"Related Work", RoleRelatedWork},
		{"RELATED WORK", RoleRelatedWork},
		{"7 Related Work", RoleRelatedWork},
		{"§7 Related Work", RoleRelatedWork},
		{"7. Related Work", RoleRelatedWork},
		{"VII. RELATED WORK", RoleRelatedWork},
		{"VII RELATED WORK", RoleRelatedWork},
		{"C. Related Work", RoleRelatedWork},
		{"7 Related Work > 7.2 Cache Side Channels", RoleRelatedWork},
		{"§7 Related Work > 7.2 Cache Side Channels > 7.2.1 Prime+Probe", RoleRelatedWork},
		{"2 Background > 2.3 Related Work", RoleRelatedWork},
		{"2 Background and Related Work", RoleRelatedWork},
		{"2 Background & Related Work", RoleRelatedWork},
		{"Related Works", RoleRelatedWork},
		{"8 Related Work and Discussion", RoleRelatedWork},
		{"2 Prior Work", RoleRelatedWork},
		{"Previous Work", RoleRelatedWork},
		{"6 Comparison with Prior Work", RoleRelatedWork},
		{"2 Literature Review", RoleRelatedWork},
		{"II. LITERATURE SURVEY", RoleRelatedWork},
		{"2 State of the Art", RoleRelatedWork},
		{"2 State-of-the-Art", RoleRelatedWork},
		{"2 Background and State of the Art", RoleRelatedWork},
		{"Related Literature", RoleRelatedWork},
		{"Chapter 2 Related Work", RoleRelatedWork},
		{"A.3 Related Approaches", RoleRelatedWork},
		{"2 Verwandte Arbeiten", RoleRelatedWork},
		{"2 Stand der Technik", RoleRelatedWork},
		{"2 Stand der Forschung", RoleRelatedWork},
		{"Ähnliche Arbeiten", RoleRelatedWork},
		{"2 Travaux connexes", RoleRelatedWork},
		{"2 Travaux antérieurs", RoleRelatedWork},
		{"2 État de l’art", RoleRelatedWork},
		{"Etat de l'art", RoleRelatedWork},
		{"2 Trabajos relacionados", RoleRelatedWork},
		{"2 Estado del arte", RoleRelatedWork},
		// References: the deepest heading only.
		{"References", RoleReferences},
		{"REFERENCES", RoleReferences},
		{"9 References", RoleReferences},
		{"References.", RoleReferences},
		{"Bibliography", RoleReferences},
		{"Works Cited", RoleReferences},
		{"Literature Cited", RoleReferences},
		{"Literature", RoleReferences},
		{"Appendix B. References", RoleReferences},
		{"Appendix: Bibliography", RoleReferences},
		{"7 Related Work > References", RoleReferences},
		{"Literaturverzeichnis", RoleReferences},
		{"Literatur", RoleReferences},
		{"Références", RoleReferences},
		{"Références bibliographiques", RoleReferences},
		{"Bibliographie", RoleReferences},
		{"Referencias", RoleReferences},
		{"Bibliografía", RoleReferences},
		// Front matter.
		{rag.MetaHeading, RoleFrontMatter},
		{"CCS Concepts", RoleFrontMatter},
		{"CCS CONCEPTS • Security and privacy → Side-channel analysis", RoleFrontMatter},
		{"Keywords", RoleFrontMatter},
		{"Index Terms", RoleFrontMatter},
		{"ACM Reference Format", RoleFrontMatter},
		{"Mots-clés", RoleFrontMatter},
		{"Palabras clave", RoleFrontMatter},
		// Body.
		{"Abstract", RoleBody},
		{"1 Introduction", RoleBody},
		{"2 Background", RoleBody},
		{"3 Threat Model > 3.1 Attacker Capabilities", RoleBody},
		{"5 Evaluation > 5.3 Comparison to State-of-the-Art Methods", RoleBody},
		{"4 Reference Monitor Design", RoleBody},
		{"4.2 Literature-Based Feature Selection", RoleBody},
		{"References > A. Proof of Lemma 3", RoleBody},
		{"Acknowledgements", RoleBody},
		{"Appendix A. Additional Results", RoleBody},
		{"5 Work Related to Scheduling Overheads in Detail and Its Many Consequences for Related Systems Today", RoleBody},
	}
	for _, c := range cases {
		if got := sourceRole(c.heading, plainBody, 7); got != c.want {
			t.Errorf("sourceRole(%q) = %q, want %q", c.heading, got, c.want)
		}
	}
}

func TestSourceRoleUnknown(t *testing.T) {
	if got := sourceRole("", "  ", 3); got != "" {
		t.Errorf("empty chunk role = %q, want unknown", got)
	}
	if got := sourceRole("", plainBody, 3); got != RoleBody {
		t.Errorf("headless prose role = %q, want body", got)
	}
}

// Generated reference lists in the common styles.
var (
	numberedRefs = `[11] A. Author and B. Writer. 2019. Fast Caches for Slow Disks. In Proceedings of a Storage Conference. 1–14.
[12] C. Person, D. Someone, and E. Other. 2020. Partitioned Last-Level Caches. ACM Transactions on Computer Systems 38, 2 (2020), 1–30.
[13] F. Name. 2021. A Note on Eviction Policies. arXiv:2101.00001.
[14] G. Coder and H. Tester. 2018. Measuring Tail Latency. In Proc. of a Systems Workshop. 22–29.
[15] I. Researcher. 2022. Contention-Aware Scheduling. IEEE Transactions on Computers 71, 4 (2022), 800–812.`
	authorYearACM = `Alice Author and Bob Writer. 2019. Fast Caches for Slow Disks. In Proceedings of a Storage Conference. 1–14. Carol Person, Dan Someone, and Eve Other. 2020. Partitioned Last-Level Caches. ACM Transactions on Computer Systems 38, 2 (2020), 1–30. Frank Name. 2021. A Note on Eviction Policies. arXiv preprint. Gina Coder and Hal Tester. 2018. Measuring Tail Latency. In Proc. of a Systems Workshop. 22–29.`
	authorYearAPA = `Author, A., & Writer, B. (2019). Fast caches for slow disks. Journal of Storage, 12(3), 45–67. Person, C., Someone, D., & Other, E. (2020). Partitioned last-level caches. Computer Systems Review, 38(2), 1–30. Name, F. (2021). A note on eviction policies. Systems Letters, 4, 10–12. Coder, G. (2018). Measuring tail latency. Performance Journal, 9(1), 22–29.`
	lncsRefs      = `1. Author, A., Writer, B.: Fast caches for slow disks. In: Storage Conference, pp. 1–14 (2019)
2. Person, C., Someone, D.: Partitioned last-level caches. Computer Systems 38(2), 1–30 (2020)
3. Name, F.: A note on eviction policies. Systems Letters 4, 10–12 (2021)
4. Coder, G., Tester, H.: Measuring tail latency. In: Systems Workshop, pp. 22–29 (2018)`
	relatedWorkProse = `Cache partitioning has a long history. Author et al. [11] partition the last-level cache by way, and Person et al. [12] extend the idea to sets. In [13], eviction is made contention-aware; Coder and Tester (2018) measure the resulting tail latency, and Researcher (2022) schedules around it. Unlike these, our scheme needs no hardware support and adapts at run time, which we show in Section 5 reduces tail latency by 12%.`
)

func TestIsCitationList(t *testing.T) {
	for name, text := range map[string]string{
		"numbered":  numberedRefs,
		"acm":       authorYearACM,
		"apa":       authorYearAPA,
		"lncs":      lncsRefs,
		"alpha":     "[ABW19] A. Author, B. Writer. Fast caches. In Storage Conference, 2019.\n[PSO20] C. Person, D. Someone. Partitioned caches. Computer Systems, 2020.\n[Nam21] F. Name. Eviction policies. arXiv:2101.00001, 2021.",
		"tail-half": "and we leave this to future work.\n" + numberedRefs,
	} {
		if !isCitationList(text) {
			t.Errorf("%s: isCitationList = false, want true", name)
		}
	}
	for name, text := range map[string]string{
		"related work prose": relatedWorkProse,
		"body":               plainBody,
		"conclusion then refs": strings.Repeat("Our evaluation shows that partitioning helps under contention and costs little otherwise. ", 12) +
			"\n[1] A. Author. 2019. Fast Caches. In Proc. of a Conference.\n[2] B. Writer. 2020. Slow Disks. In Proc. of a Workshop.\n[3] C. Person. 2021. Caches. Journal 3.",
		"numbered steps": "1. Install the kernel module. 2. Reboot the machine. 3. Run the benchmark for 2019 iterations. 4. Collect the traces.",
	} {
		if isCitationList(text) {
			t.Errorf("%s: isCitationList = true, want false", name)
		}
	}
}

func TestSourceRoleFromText(t *testing.T) {
	// A reference list whose heading the chunker missed is still references.
	if got := sourceRole("9 Conclusion", numberedRefs, 12); got != RoleReferences {
		t.Errorf("reference list under Conclusion = %q, want references", got)
	}
	// Related work that cites with numbers stays related work.
	if got := sourceRole("7 Related Work", relatedWorkProse, 11); got != RoleRelatedWork {
		t.Errorf("related-work prose = %q, want related_work", got)
	}
	refBlock := "ACM Reference Format:\nA. Author and B. Writer. 2024. A Log-Structured Merge Tree. In Proceedings of a Systems Conference. ACM, New York, NY, USA, 14 pages. https://doi.org/10.1145/0000000.0000000"
	if got := sourceRole("", refBlock, 1); got != RoleFrontMatter {
		t.Errorf("reference-format block = %q, want front_matter", got)
	}
	if got := sourceRole("", "To cite this article: A. Author (2021) Fast Caches, Journal of Storage, 12:3, 45-67, DOI: 10.1000/xyz.2021.123", 1); got != RoleFrontMatter {
		t.Errorf("cite-this-article block = %q, want front_matter", got)
	}
	title := "Fast Caches for Slow Disks\nAlice Author\nExample University\nalice@example.edu\nBob Writer\nExample Institute\nbob@example.org"
	if got := sourceRole("", title, 1); got != RoleFrontMatter {
		t.Errorf("title block = %q, want front_matter", got)
	}
	// The same block on page 3 is not a title block, and an abstract with
	// a corresponding-author footnote stays body.
	if got := sourceRole("", title, 3); got != RoleBody {
		t.Errorf("emails on page 3 = %q, want body", got)
	}
	abstract := "Alice Author (alice@example.edu)\nAbstract. " + strings.Repeat("We present a cache partitioning scheme that adapts at run time. ", 10)
	if got := sourceRole("", abstract, 1); got != RoleBody {
		t.Errorf("abstract with author email = %q, want body", got)
	}
	if got := sourceRole("", "Permission to make digital or hard copies of all or part of this work for personal or classroom use is granted without fee provided that copies are not made or distributed for profit.", 1); got != RoleFrontMatter {
		t.Errorf("permission block = %q, want front_matter", got)
	}
}

func TestRoleOf(t *testing.T) {
	if got := roleOf(Source{External: true, Text: numberedRefs}); got != RoleBody {
		t.Errorf("external abstract role = %q, want body", got)
	}
	if got := roleOf(Source{Role: RoleRelatedWork, SectionHeading: "1 Introduction", Text: plainBody}); got != RoleRelatedWork {
		t.Errorf("a set role is kept, got %q", got)
	}
	r := &rag.SearchResult{DocID: "d", SectionHeading: "2 Related Work > 2.1 Caches", Text: plainBody, Page: 2, ChunkIndex: 4}
	if s := sourceFromResult(r); s.Role != RoleRelatedWork || s.ChunkIndex != 4 || s.DocID != "d" {
		t.Errorf("sourceFromResult = %+v", s)
	}
}

func TestRoleCounts(t *testing.T) {
	sources := []Source{
		{SectionHeading: "1 Introduction", Text: plainBody},
		{SectionHeading: "3 Design", Text: plainBody},
		{SectionHeading: "7 Related Work", Text: plainBody},
		{SectionHeading: "References", Text: numberedRefs},
		{SectionHeading: rag.MetaHeading, Text: "Title: Fast Caches"},
		{},
	}
	if got, want := roleCounts(sources), "body=2 related_work=1 references=1 front_matter=1 unknown=1"; got != want {
		t.Errorf("roleCounts = %q, want %q", got, want)
	}
}

func TestStoredSourcesGetRoles(t *testing.T) {
	raw, _ := json.Marshal([]Source{
		{DocID: "d", SectionHeading: "7 Related Work", Text: plainBody, ChunkIndex: 3},
		{DocID: "d", SectionHeading: "1 Introduction", Text: plainBody, ChunkIndex: 0, Role: RoleRelatedWork},
	})
	got := decodeStoredSources(raw)
	if got[0].Role != RoleRelatedWork {
		t.Errorf("old stored source role = %q, want related_work", got[0].Role)
	}
	if got[1].Role != RoleRelatedWork {
		t.Errorf("a stored role must be kept, got %q", got[1].Role)
	}
}

func TestSourceHeaderShowsRole(t *testing.T) {
	sources := []Source{
		{DocID: "d1", Page: 11, SectionHeading: "7 Related Work", Text: relatedWorkProse, ChunkIndex: 30},
		{DocID: "d1", Page: 14, SectionHeading: "References", Text: numberedRefs, ChunkIndex: 40},
		{DocID: "d1", Page: 1, SectionHeading: rag.MetaHeading, Text: "Title: Fast Caches", ChunkIndex: 0},
		{DocID: "d1", Page: 5, SectionHeading: "5 Evaluation", Text: plainBody, ChunkIndex: 20},
	}
	for _, biblio := range []bool{true, false} {
		ctx := formatSourceBlocksGrouped(sources, nil, nil, biblio)
		for _, want := range []string{
			"[Source 1] Page: 11, Section: 7 Related Work (related work)\n",
			"[Source 2] Page: 14, Section: References (bibliography)\n",
			"[Source 3] Page: 1, Section: " + rag.MetaHeading + " (front matter)\n",
			"[Source 4] Page: 5, Section: 5 Evaluation\n",
		} {
			if !strings.Contains(ctx, want) {
				t.Errorf("biblio=%v: context lacks %q:\n%s", biblio, want, ctx)
			}
		}
	}
	ext := formatSourceBlocksGrouped([]Source{{DocID: "external:10.1/x", External: true, Role: RoleBody, Description: "T", Text: "An abstract.", ChunkIndex: -1}}, nil, nil, true)
	if strings.Contains(ext, "(related work)") || strings.Contains(ext, "(bibliography)") {
		t.Errorf("external source carries a role mark:\n%s", ext)
	}
}

func TestAnswerContractsCarryRoleRule(t *testing.T) {
	for _, biblio := range []bool{true, false} {
		c := answerContractFor(biblio)
		for _, want := range []string{`"(related work)"`, `"(bibliography)"`, "describes OTHER papers", "never as evidence of what the cited paper itself does or finds"} {
			if !strings.Contains(c, want) {
				t.Errorf("answerContractFor(%v) lacks %q", biblio, want)
			}
		}
	}
	if !strings.Contains(answerContractFor(true), "or say the library holds no text of it") {
		t.Error("multi-paper contract lacks the no-text fallback")
	}
}

func TestReferencesDemotedUnlessBibliographic(t *testing.T) {
	mk := func() []Source {
		return []Source{
			{DocID: "a", SectionHeading: "References", Text: numberedRefs, Score: 0.9},
			{DocID: "b", SectionHeading: "7 Related Work", Text: relatedWorkProse, Score: 0.8},
			{DocID: "c", SectionHeading: "5 Evaluation", Text: plainBody, Score: 0.6},
		}
	}
	out := demoteNoiseSections(mk(), "How does cache partitioning reduce tail latency?")
	if out[0].DocID != "b" || out[1].DocID != "c" || out[2].DocID != "a" {
		t.Errorf("topical question order = %s %s %s, want b c a (references demoted, related work kept)", out[0].DocID, out[1].DocID, out[2].DocID)
	}
	if out[0].Score != 0.8 {
		t.Errorf("related work score = %v, want unchanged 0.8", out[0].Score)
	}
	for _, q := range []string{
		"Which papers cite the partitioned cache work?",
		"Who wrote Fast Caches for Slow Disks?",
		"In which venue was it published?",
		"What year was the eviction paper published?",
		"Welche Arbeiten zitieren diesen Ansatz?",
	} {
		out := demoteNoiseSections(mk(), q)
		if out[0].DocID != "a" || out[0].Score != 0.9 {
			t.Errorf("%q: references demoted (first %s at %.2f)", q, out[0].DocID, out[0].Score)
		}
	}
	// Front matter is demoted for every question.
	fm := []Source{{SectionHeading: rag.MetaHeading, Text: "Title: X", Score: 0.9}, {SectionHeading: "1 Introduction", Text: plainBody, Score: 0.5}}
	if out := demoteNoiseSections(fm, "Who wrote X?"); out[0].SectionHeading != "1 Introduction" {
		t.Errorf("front matter not demoted for a bibliographic question")
	}
}

func TestIsBibliographicQuestion(t *testing.T) {
	for _, q := range []string{"who are the authors of the LSM paper", "papers citing Smith", "what conference was it at? which venue", "list of references on caching"} {
		if !isBibliographicQuestion(q) {
			t.Errorf("%q: want bibliographic", q)
		}
	}
	for _, q := range []string{"How does the reference monitor enforce isolation?", "What does related work say about caching?", "Describe the eviction policy", "excited about specific results"} {
		if isBibliographicQuestion(q) {
			t.Errorf("%q: want not bibliographic", q)
		}
	}
}

func TestPreferOwnLeadChunks(t *testing.T) {
	lead := []Source{
		{DocID: "a", ChunkIndex: 1, Page: 1, Text: "Fast Caches\nAlice Author\nalice@example.edu\nBob Writer\nbob@example.org"},
		{DocID: "a", ChunkIndex: 2, SectionHeading: "Abstract", Text: plainBody},
		{DocID: "a", ChunkIndex: 3, SectionHeading: "CCS Concepts", Text: "Computer systems organization"},
		{DocID: "a", ChunkIndex: 4, SectionHeading: "1 Introduction", Text: plainBody},
		{DocID: "a", ChunkIndex: 5, SectionHeading: "1 Introduction", Text: plainBody},
		{DocID: "b", ChunkIndex: 1, Page: 1, Text: "Only A Title\ncarol@example.edu"},
	}
	got := preferOwnLeadChunks(lead, 3)
	var keys []string
	for _, s := range got {
		keys = append(keys, neighborKey(s.DocID, s.ChunkIndex))
	}
	if want := "a:2 a:4 a:5 b:1"; strings.Join(keys, " ") != want {
		t.Errorf("lead chunks = %q, want %q", strings.Join(keys, " "), want)
	}
}
