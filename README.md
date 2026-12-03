<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="brand/svg/amberglow-lockup-reversed.svg">
    <img src="brand/svg/amberglow-lockup.svg" alt="Amberglow" height="64">
  </picture>
</p>

<p align="center">
  A reference manager that answers from your papers.<br>
  Ask a question; every answer cites the paper and page it came from.
</p>

<p align="center">
  <a href="https://amberglow.app"><strong>Try it at amberglow.app →</strong></a>
</p>

---

## Try it

The easiest way to use Amberglow is the hosted version at
**[amberglow.app](https://amberglow.app)**: sign in with Google or GitHub and
request access. No setup, and nothing to run.

## Run it yourself

### Quickstart

You need [Docker](https://docs.docker.com/get-docker/) with Compose and an
[OpenAI API key](https://platform.openai.com/api-keys). (For local models, see
[Ollama](#with-ollama-fully-local) below.)

```sh
git clone https://github.com/Jumpst3r/amberglow.git
cd amberglow
```

Write a `.env` with your password and key; the three secrets are generated
for you:

```sh
cat > .env <<EOF
AMBERGLOW_PASSWORD=choose-a-password
OPENAI_API_KEY=sk-...
LLM_MODEL=gpt-4.1
LLM_MODEL_LIGHT=gpt-4.1-mini
JWT_SECRET=$(openssl rand -hex 32)
POSTGRES_PASSWORD=$(openssl rand -hex 32)
QDRANT_API_KEY=$(openssl rand -hex 32)
EOF
```

Start it:

```sh
docker compose up -d
```

The first start builds the images, which takes a few minutes. Then open
<http://localhost>, sign in with your password, and drop in a PDF (or load the
four example papers). Ask a question once it shows as ready.

If something is off, `docker compose ps` shows which service is unhealthy and
`docker compose logs -f backend ingestion-worker` says why. To update later:
`git pull && docker compose up -d --build`.

### With Ollama, fully local

```sh
ollama pull llama3.1
ollama pull nomic-embed-text
```

Use this `.env` instead:

```sh
cat > .env <<EOF
AMBERGLOW_PASSWORD=choose-a-password
OPENAI_BASE_URL=http://host.docker.internal:11434/v1
LLM_MODEL=llama3.1
EMBEDDING_MODEL=nomic-embed-text
EMBEDDING_DIMENSIONS=768
JWT_SECRET=$(openssl rand -hex 32)
POSTGRES_PASSWORD=$(openssl rand -hex 32)
QDRANT_API_KEY=$(openssl rand -hex 32)
EOF
```

On Linux, Ollama must listen on more than loopback for the containers to
reach it: start it with `OLLAMA_HOST=0.0.0.0`.

The embedding model and its dimensions are fixed when the index is first
created; choose them before adding papers.

### Serving it at another address

Port 80 taken? Set `HTTP_PORT=8080` in `.env`. Any address other than
`http://localhost` must be listed in `CORS_ORIGINS` (for example
`CORS_ORIGINS=http://localhost:8080` or `https://papers.example.org`), or
sign-in is refused. Sign-in cookies are HTTPS-only, so to use Amberglow from
other machines, put it behind a reverse proxy that terminates TLS.

### More

Everything else is optional and documented in [`.example.env`](.example.env)
(a complete `.env` to copy from):

- **A reranker** (`RERANK_*`) for better-ordered sources: Cohere's API, or a
  vLLM or LiteLLM server.
- **Several users** (`OIDC_*`, `SIGNUP_MODE`, `ADMIN_EMAILS`): sign-in through
  any OpenID Connect provider (Keycloak, Authentik, Google, your
  institution's), instead of the single password.
- **Email** (`SMTP_*`) for approvals and the weekly digest.
- **DBLP enrichment** from a local index: see
  [`backend/cmd/dblpindex`](backend/cmd/dblpindex/main.go).

Uploaded PDFs live in the `files` Docker volume and everything else in
`postgres_data` and `qdrant_data`: back up all three.

## Branding

The Amberglow name and the bookmark logo are trademarks, not covered by the
code's license. Use them to refer to the project; if you run a modified
version for others, give it a different name and logo. See
[TRADEMARKS.md](TRADEMARKS.md) and the [brand assets](brand/).

## License

Amberglow is free software under the [GNU AGPL v3](LICENSE): if you run a
modified version as a service, its users are entitled to its source. The
browser extension ([`extension/`](extension/)) is under the
[MIT license](extension/LICENSE).

Contributions are welcome: see [CONTRIBUTING.md](CONTRIBUTING.md).
