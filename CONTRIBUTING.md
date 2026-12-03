# Contributing to Amberglow

Thanks for helping. Bug reports, fixes and improvements are all welcome.

## Before you start

- **Bugs:** open an issue with what you did, what happened and what you
  expected. Logs from `docker compose logs backend ingestion-worker` help.
- **Larger changes:** open an issue first to agree on the approach, so your
  work is not wasted on something that does not fit.
- **Security issues:** do not open a public issue. Report them privately as
  described in [SECURITY.md](SECURITY.md).

## Development

Run the stack as described in the [README](README.md). Then:

```sh
cd backend && go vet ./... && go test ./...
cd frontend && npm ci && npm run lint && npm test && npm run build
```

Backend tests that need a database run when `TEST_POSTGRES_URL` points at an
empty Postgres, and skip otherwise.

Keep pull requests focused, with tests for the behaviour you change and a
description that says why.

## Pull request titles

Pull requests are squash-merged, so the title becomes the commit on `main`, and
the [changelog](CHANGELOG.md) and version numbers are generated from those
commits. Titles follow [Conventional Commits](https://www.conventionalcommits.org/)
(a check enforces it):

| Type | For | In the changelog |
|---|---|---|
| `feat` | a new feature | yes (next minor version) |
| `fix` | a bug fix | yes (next patch version) |
| `perf` | a performance improvement | yes |
| `revert` | undoing an earlier change | yes |
| `docs`, `refactor`, `test`, `build`, `ci`, `chore` | everything else | no |

Add a scope in parentheses when it helps, and `!` for a breaking change:
`fix(extension): keep the token after an update`,
`feat(api)!: remove the v1 export endpoint`. Write the title for someone
reading the changelog. Do not edit `CHANGELOG.md` by hand.

## Contributor License Agreement

Before your first pull request can be merged, you will be asked to sign the
[Contributor License Agreement](CLA.md) (CLA). A bot comments on the pull
request with a link; signing takes a minute and covers all your future
contributions.

The CLA lets the project keep offering Amberglow under more than one license
(the AGPL here, and the terms of the hosted service), which an AGPL
contribution alone would not allow. You keep the copyright to your work, and
the CLA commits the project to keeping every released contribution available
under the AGPL.
