# Security policy

## Reporting a vulnerability

Please do not report security problems in public issues, pull requests or
discussions.

Report them privately through GitHub instead:
**[Report a vulnerability](https://github.com/Jumpst3r/amberglow/security/advisories/new)**
(the repository's Security tab, then "Report a vulnerability").

A useful report says:

- the version (release tag or commit) and how it runs: Docker Compose, single
  password or OIDC sign-in, which model provider;
- what an attacker can do, and what they need first (an account, a shared
  collection, a crafted PDF or web page, ...);
- the steps to reproduce it, or a proof of concept.

## What happens next

- You get an acknowledgement within 5 working days.
- We agree on the issue and its severity with you, and keep you updated
  while a fix is prepared.
- The fix is released and a GitHub security advisory published, normally
  within 90 days of your report. You are credited in the advisory unless you
  would rather not be.

Please keep the details private until the advisory is out.

## Supported versions

Fixes go into the latest release and `main`. Older releases do not get
backports: upgrade to the latest release.

## Scope

In scope: everything in this repository, namely the backend and ingestion
worker, the web app, the browser extension, the Word add-in, and the defaults
in `docker-compose.yml` and `.example.env`.

The hosted service at [amberglow.app](https://amberglow.app) runs this code.
Report problems with it the same way. When you test it, use only accounts
you own, do not access other people's data, and do not run load tests or
high-volume automated scans against it.

Not in scope:

- findings that need an administrator account or control of the server;
- weaknesses in a deployment's own setup, such as Postgres or Qdrant exposed
  to the internet, missing TLS, or weak secrets in `.env`;
- denial of service by volume;
- scanner output without a demonstrated impact.

## Running your own instance

- Generate `JWT_SECRET`, `POSTGRES_PASSWORD` and `QDRANT_API_KEY` randomly
  (`openssl rand -hex 32`) and keep `.env` out of version control.
- Serve Amberglow over HTTPS, behind a reverse proxy that terminates TLS.
- Expose only the web front end; Postgres and Qdrant stay on the internal
  Compose networks.
- Update to new releases: they are listed, with their security fixes, in
  [CHANGELOG.md](CHANGELOG.md) and the GitHub releases.
