# Security policy

## Reporting a vulnerability

Please report security problems privately through GitHub, not in public
issues, pull requests or discussions:
**[Report a vulnerability](https://github.com/Jumpst3r/amberglow/security/advisories/new)**
(the repository's Security tab, then "Report a vulnerability").

Please include:

- the version (release tag or commit) and how it runs: Docker Compose, single
  password or OIDC sign-in, which model provider;
- what an attacker can do, and what they need first (an account, a shared
  collection, a crafted PDF or web page, ...);
- steps to reproduce it, or a proof of concept.

## What happens next

- We acknowledge your report within 5 working days.
- We agree on the issue and its severity with you, and keep you updated while
  we prepare a fix.
- We release the fix and publish a GitHub security advisory, normally within
  90 days of your report. The advisory credits you unless you'd rather it
  didn't.

Please keep the details private until the advisory is out.

## Supported versions

Fixes go into the latest release and `main`. Older releases don't get
backports, so upgrade to the latest release.

## Scope

In scope is everything in this repository: the backend and ingestion worker,
the web app, the browser extension, the Word add-in, and the defaults in
`docker-compose.yml` and `.example.env`.

The hosted service at [amberglow.app](https://amberglow.app) runs this code;
report problems with it the same way. When you test it, use only accounts you
own, don't access other people's data, and don't run load tests or
high-volume automated scans against it.

Out of scope:

- findings that need an administrator account or control of the server;
- weaknesses in a deployment's own setup, such as Postgres or Qdrant exposed
  to the internet, missing TLS, or weak secrets in `.env`;
- denial of service by volume;
- scanner output without a demonstrated impact.

## Running your own instance

- Generate `JWT_SECRET`, `POSTGRES_PASSWORD`, `QDRANT_API_KEY` and
  `WORKER_INTERNAL_TOKEN` randomly (`openssl rand -hex 32`), or leave them
  empty for the setup service to generate, and keep `.env` out of version
  control.
- Serve Amberglow over HTTPS, behind a reverse proxy that terminates TLS.
- Expose only the web front end. Postgres and Qdrant stay on the internal
  Compose networks.
- Leave the ingestion worker behind `egress-gateway`: it has no internet
  access of its own, and the gateway only lets it reach your model server and
  a fixed list of metadata APIs (`EGRESS_ALLOWED_HOSTS` adds to the list).
- Update to new releases. [CHANGELOG.md](CHANGELOG.md) and the GitHub
  releases list them with their security fixes.
