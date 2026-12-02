# Metadata extraction evaluation set

`cases.json` holds the leading pages (as pdftotext gives them) of the kinds of
PDF the library ingests — papers, theses, reports, datasheets, standards,
books, slides, patents, press articles — each with what a careful reader would
extract. The texts are synthetic and abridged; names, companies and titles are
invented. Standard numbers and issuing bodies are real identifiers.

- `go test ./rag -run WorkEval` (offline, every build) checks that the pattern
  checks (RFC/ISO/IEEE/3GPP/ETSI numbers, ISBN, arXiv stamps) find what the
  pages carry and never overturn a right answer.
- `go run ./hosted/cmd/metadataeval` (needs the hosted Azure OpenAI credentials) runs the model
  over the set and prints per-field accuracy. Run it before and after a prompt,
  schema or model change.
- `go run ./hosted/cmd/metadataeval -extract file.pdf` prints a new case from a PDF to
  fill in. Keep personal data out: this file is committed.

`expect` fields: `item_type` (and `alt_types` also accepted),
`is_research_paper`, `title_contains`, `authors_contains`, `authors_exclude`,
`publisher` / `publisher_contains`, `number` / `number_contains`,
`version_contains`, `date` (exact ISO; `""` means none), `genre_contains`,
`isbn`. Strings compare case-insensitively; a field left out is not checked.
