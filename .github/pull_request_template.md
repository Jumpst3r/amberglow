<!--
Title: Conventional Commits, because it becomes the commit on main and the
CHANGELOG.md entry. For example:
  feat(extension): save the open tab with a keyboard shortcut
  fix: keep citations when a document is restored from the trash
See CONTRIBUTING.md for the types.
-->

## What and why

<!-- What changes, and the problem it solves. Link the issue: "Fixes #123". -->

## How it was tested

<!-- Tests added or changed, and anything you checked by hand. -->

## Checklist

- [ ] `go vet ./... && go test ./...` (backend) and `npm run lint && npm test && npm run build` (frontend) pass for the parts I changed.
- [ ] New behaviour has tests.
- [ ] A new migration is additive and has a working `down`.
- [ ] Every new read of `documents` filters on `deleted_at`.
- [ ] No legacy identifier is renamed (`techno-rag`/`technorag` storage names, Word document tags, add-in IDs, drag MIME types).
- [ ] No abstracts, full text or PDFs from third parties in test fixtures.
