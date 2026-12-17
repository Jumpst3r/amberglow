# Contributing to Amberglow

Thanks for helping. Bug reports, fixes and improvements are all welcome.

## Before you start

- **Bugs:** open an issue with the template for amberglow.app or for your own
  instance, saying what you did, what happened and what you expected. Logs
  from `docker compose logs backend ingestion-worker` help.
- **Larger changes:** open an issue first, so we can agree on the approach
  before you spend time on it.
- **Security problems:** report them privately, as [SECURITY.md](SECURITY.md)
  describes, never in a public issue.

## Development

Run the stack as the [README](README.md) describes, then check your change:

```sh
cd backend && go build ./... && go vet ./... && go test ./...
cd frontend && npm ci && npm run lint && npm test && npm run build
```

Backend tests that need a database run when `TEST_POSTGRES_URL` points at an
empty Postgres, and skip otherwise. They don't clean up after each other, so
recreate the database before a full run and pass `-p 1` to `go test`.

## Pull requests

Keep each pull request focused, with tests for the behaviour you change and a
description that says why. The pull request template has a checklist of the
project's rules: additive migrations, trash guards on `documents`, legacy
identifiers and test fixtures.

Pull requests are squash-merged, so the title becomes the commit on `main`
and the changelog entry. It must follow
[Conventional Commits](https://www.conventionalcommits.org/): `feat`, `fix`,
`perf` and `revert` appear in the changelog; `docs`, `refactor`, `test`,
`build`, `ci` and `chore` don't. A scope is optional, and `!` before the colon
marks a breaking change:

```text
fix: keep citations when a paper is restored
feat(extension): save the open tab with a shortcut
```

A check enforces the format and reruns when you edit the title.

People who use Amberglow read the changelog, not only people who work on it,
so write a `feat` or `fix` title as what changes for them ("cited papers stay
in the rail after a reload"), not how the code changed ("move rail state into
the store"). Give a change that only someone running their own instance
notices (the installer, Docker images, Compose, nginx, configuration) the
`self-host` scope, so a changelog page for an instance's users can leave it
out:

```text
fix(self-host): keep the installer's .env readable by its owner only
```

## Contributor License Agreement

Before your first pull request can be merged, you sign the
[Contributor License Agreement](CLA.md). A bot comments on the pull request
with a link; signing takes a minute and covers all your future
contributions.

The CLA lets the project keep offering Amberglow under more than one license
(the AGPL here, and the terms of the hosted service), which an AGPL
contribution alone would not allow. You keep the copyright to your work.
