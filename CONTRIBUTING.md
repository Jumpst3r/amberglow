# Contributing to Amberglow

Thanks for helping. Bug reports, fixes and improvements are all welcome.

## Before you start

- **Bugs:** open an issue with what you did, what happened and what you
  expected. Logs from `docker compose logs backend ingestion-worker` help.
- **Larger changes:** open an issue first to agree on the approach, so your
  work is not wasted on something that does not fit.
- **Security issues:** do not open a public issue. Use GitHub's private
  vulnerability reporting on this repository.

## Development

Run the stack as described in the [README](README.md). Then:

```sh
cd backend && go vet ./... && go test ./...
cd frontend && npm ci && npm run lint && npm test && npm run build
```

Backend tests that need a database run when `TEST_POSTGRES_URL` points at an
empty Postgres, and skip otherwise.

Keep pull requests focused, with tests for the behaviour you change and a
commit message that says why.

## Contributor License Agreement

Before your first pull request can be merged, you will be asked to sign a
Contributor License Agreement (CLA). A bot comments on the pull request with
a link; signing takes a minute and covers all your future contributions.

The CLA lets the project keep offering Amberglow under more than one license
(the AGPL here, and the terms of the hosted service), which an AGPL
contribution alone would not allow. You keep the copyright to your work.
