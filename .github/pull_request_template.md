<!--
The title becomes the commit on main and the changelog entry, so use
Conventional Commits: `fix: keep citations when a paper is restored`,
`feat(extension): save the open tab with a shortcut`. Say what changes for
the people using Amberglow, and use the `self-host` scope for what only
someone running an instance notices. See CONTRIBUTING.md.
-->

## What and why

<!-- What changes and which problem it solves. "Fixes #123" links the issue. -->

## Testing

<!-- Tests you added, and what you checked by hand. Screenshots for UI changes. -->

## Checklist

- [ ] Backend (`go vet ./... && go test ./...`) and frontend (`npm run lint && npm test && npm run build`) checks pass for what I changed.
- [ ] New behaviour has tests.
- [ ] Migrations are additive and have a working `down`.
- [ ] New reads of `documents` filter on `deleted_at`.
- [ ] No legacy identifiers renamed (`techno-rag`/`technorag` storage names, Word document tags, add-in IDs, drag MIME types).
- [ ] No third-party abstracts, full text or PDFs in test fixtures.
