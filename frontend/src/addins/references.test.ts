import { describe, expect, it } from "vitest";
import type { CslItem } from "../lib/csl";
import { toBibtex, toRis } from "./references";

const article: CslItem = {
  id: "d1",
  type: "article-journal",
  title: "Costs & benefits of 100% recall",
  author: [{ family: "Doe", given: "Jane" }, { literal: "WHO" }],
  "container-title": "Journal of Things",
  volume: "4",
  issue: "2",
  page: "10-20",
  DOI: "10.1000/x_y",
  issued: { "date-parts": [[2020, 5]] },
};

describe("toBibtex", () => {
  it("writes typed entries with escaped fields and unique keys", () => {
    const out = toBibtex([article, { ...article, id: "d2" }]);
    expect(out).toContain("@article{doe2020costs,");
    expect(out).toContain("@article{doe2020costs2,");
    expect(out).toContain("title = {Costs \\& benefits of 100\\% recall}");
    expect(out).toContain("author = {Doe, Jane and {WHO}}");
    expect(out).toContain("journal = {Journal of Things}");
    expect(out).toContain("pages = {10--20}");
    expect(out).toContain("doi = {10.1000/x_y}");
  });

  it("keeps a stored cite key", () => {
    expect(toBibtex([{ ...article, "citation-key": "doe2020" }])).toContain("@article{doe2020,");
  });
});

describe("toRis", () => {
  it("writes one tagged record per paper", () => {
    const out = toRis([article]);
    expect(out.split("\n")).toEqual([
      "TY  - JOUR",
      "AU  - Doe, Jane",
      "AU  - WHO",
      "TI  - Costs & benefits of 100% recall",
      "T2  - Journal of Things",
      "PY  - 2020",
      "VL  - 4",
      "IS  - 2",
      "SP  - 10",
      "EP  - 20",
      "DO  - 10.1000/x_y",
      "ER  -",
    ]);
  });
});

describe("web pages", () => {
  const page: CslItem = {
    id: "w1",
    type: "webpage",
    title: "GNSS_SDR home",
    author: [{ family: "Prades", given: "Carles" }],
    "container-title": "GNSS-SDR",
    URL: "https://gnss-sdr.org/a_b#x%20y",
    issued: { "date-parts": [[2021, 9, 27]] },
    accessed: { "date-parts": [[2021, 12, 7]] },
  };

  it("writes BibTeX as @misc with the address and access date", () => {
    const out = toBibtex([page]);
    expect(out).toContain("@misc{prades2021gnsssdr,");
    expect(out).toContain("title = {GNSS\\_SDR home}");
    expect(out).toContain("howpublished = {\\url{https://gnss-sdr.org/a_b\\#x\\%20y}}");
    expect(out).toContain("note = {GNSS-SDR. Accessed: 2021-12-07}");
    expect(out).not.toContain("journal");
  });

  it("writes RIS with the access date and full date", () => {
    const lines = toRis([page]).split("\n");
    expect(lines[0]).toBe("TY  - ELEC");
    expect(lines).toContain("T2  - GNSS-SDR");
    expect(lines).toContain("DA  - 2021/09/27/");
    expect(lines).toContain("Y2  - 2021/12/07/");
    expect(toRis([{ ...page, type: "post-weblog" }]).split("\n")[0]).toBe("TY  - BLOG");
  });
});

describe("works that are not papers", () => {
  it("writes a report with its institution, number, type and access date", () => {
    const report: CslItem = {
      id: "r1", type: "report", title: "Measuring Things", author: [{ literal: "ENISA" }],
      publisher: "ENISA", number: "TR-4", genre: "Technical report", "publisher-place": "Athens",
      URL: "https://example.org/r.pdf", issued: { "date-parts": [[2025]] }, accessed: { "date-parts": [[2026, 11, 30]] },
    };
    const bib = toBibtex([report]);
    expect(bib).toContain("@techreport{");
    expect(bib).toContain("institution = {ENISA}");
    expect(bib).toContain("number = {TR-4}");
    expect(bib).toContain("type = {Technical report}");
    expect(bib).toContain("address = {Athens}");
    expect(bib).toContain("urldate = {2026-11-30}");
    expect(bib).not.toContain("publisher =");
    const ris = toRis([report]).split("\n");
    expect(ris[0]).toBe("TY  - RPRT");
    expect(ris).toContain("IS  - TR-4");
    expect(ris).toContain("Y2  - 2026/11/30/");
  });

  it("types standards, talks, software, datasets and books", () => {
    const ty = (type: string) => toRis([{ id: "x", type, title: "T" }]).split("\n")[0];
    expect(ty("standard")).toBe("TY  - STAND");
    expect(ty("speech")).toBe("TY  - SLIDE");
    expect(ty("software")).toBe("TY  - COMP");
    expect(ty("dataset")).toBe("TY  - DATA");
    expect(ty("article-magazine")).toBe("TY  - MGZN");
    expect(ty("patent")).toBe("TY  - PAT");
    expect(toBibtex([{ id: "s", type: "standard", title: "HTTP", publisher: "IETF" }])).toContain("type = {Standard}");
    const talk = toBibtex([{ id: "t", type: "speech", title: "Talk", "event-title": "FOSDEM 2024", "container-title": "FOSDEM 2024" }]);
    expect(talk).toContain("@misc{");
    expect(talk).toContain("howpublished = {FOSDEM 2024}");
    expect(talk).not.toContain("journal");
    const book = toBibtex([{ id: "b", type: "book", title: "Deep Learning", publisher: "MIT Press", ISBN: "9780262035613", edition: "2" }]);
    expect(book).toContain("isbn = {9780262035613}");
    expect(book).toContain("edition = {2}");
    expect(book).toContain("publisher = {MIT Press}");
  });
});

describe("exports of crafted references", () => {
  const crafted: CslItem = {
    ...article,
    title: "Closed} , note = {forged",
    author: [{ family: "Doe}", given: "Jane" }, { literal: "W}HO" }],
    DOI: "10.1000/x}y",
    "citation-key": "k,\n  note = {forged}}\n@misc{y",
  };

  it("keeps every BibTeX field balanced and passes over an unsafe cite key", () => {
    const out = toBibtex([crafted]);
    expect(out.match(/^@/gm)).toHaveLength(1);
    expect(out).not.toContain("note = {forged");
    expect(out).toContain("title = {Closed\\} , note = \\{forged}");
    expect(out).toContain("author = {Doe\\}, Jane and {W\\}HO}}");
    expect(out).toContain("doi = {10.1000/x%7Dy}");
    expect(out.startsWith("@article{doe2020closed,")).toBe(true);
    let depth = 0;
    for (let i = 0; i < out.length; i++) {
      if (out[i] === "\\") i++;
      else if (out[i] === "{") depth++;
      else if (out[i] === "}" && --depth < 0) throw new Error(`unbalanced at ${i}: ${out}`);
    }
    expect(depth).toBe(0);
  });

  it("keeps each RIS value on its own line", () => {
    const out = toRis([{ ...article, title: "A\nER  - \n\nTY  - JOUR\r\nTI  - Forged" }]);
    const lines = out.split("\n");
    expect(lines.filter((l) => l.startsWith("TY  -"))).toHaveLength(1);
    expect(lines.filter((l) => l.startsWith("ER  -"))).toHaveLength(1);
    expect(lines).toContain("TI  - A ER  -  TY  - JOUR TI  - Forged");
  });
});
