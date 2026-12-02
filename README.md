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

You need [Docker](https://docs.docker.com/get-docker/) with Compose, and a
model API: an [OpenAI](https://platform.openai.com/) key, or any
OpenAI-compatible server such as [Ollama](https://ollama.com/), vLLM or
LiteLLM.

```sh
git clone https://github.com/Jumpst3r/amberglow.git
cd amberglow
cp .example.env .env
```

Edit `.env` and set at least:

```sh
AMBERGLOW_PASSWORD=...   # what you will sign in with
JWT_SECRET=...           # random: openssl rand -hex 32
POSTGRES_PASSWORD=...    # random
QDRANT_API_KEY=...       # random

OPENAI_API_KEY=sk-...
LLM_MODEL=gpt-4.1
LLM_MODEL_LIGHT=gpt-4.1-mini
```

Then start it and open <http://localhost>:

```sh
docker compose up -d
```

### With Ollama, fully local

```sh
ollama pull llama3.1
ollama pull nomic-embed-text
```

```sh
OPENAI_BASE_URL=http://host.docker.internal:11434/v1
OPENAI_API_KEY=
LLM_MODEL=llama3.1
EMBEDDING_MODEL=nomic-embed-text
EMBEDDING_DIMENSIONS=768
```

The embedding model and its dimensions are fixed when the index is first
created; choose them before adding papers.

### More

Everything else is optional and documented in [`.example.env`](.example.env):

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
browser extension ([`extension/`](extension/)) and the Google Docs add-on
([`integrations/gdocs/`](integrations/gdocs/)) are under the
[MIT license](extension/LICENSE).

Contributions are welcome: see [CONTRIBUTING.md](CONTRIBUTING.md).
