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
  <a href="https://amberglow.app"><strong>Try it at amberglow.app</strong></a>
</p>

## Quick start

You need [Docker](https://docs.docker.com/get-docker/) with Compose.

With an [OpenAI](https://platform.openai.com/) key:

```sh
git clone https://github.com/Jumpst3r/amberglow.git && cd amberglow
echo "OPENAI_API_KEY=sk-..." > .env
docker compose up -d
```

Or fully local, with [Ollama](https://ollama.com/):

```sh
ollama pull llama3.1 && ollama pull nomic-embed-text
git clone https://github.com/Jumpst3r/amberglow.git && cd amberglow
cat > .env <<EOF
OPENAI_BASE_URL=http://host.docker.internal:11434/v1
LLM_MODEL=llama3.1
EMBEDDING_MODEL=nomic-embed-text
EMBEDDING_DIMENSIONS=768
EOF
docker compose up -d
```

To pick models that suit your hardware instead, see [Local models](#local-models).

Open <http://localhost> and sign in with the password from
`docker compose logs setup`.

## Self-hosting

Every setting is listed in [`.example.env`](.example.env). Anything you put
in `.env` wins, including your own `AMBERGLOW_PASSWORD`.

### Local models

Not sure what your machine can handle? On Linux or macOS, let
`scripts/pick-local-model.sh` choose: it reads your memory and GPU, asks
[canirun.ai](https://canirun.ai/)'s API which models fit, and writes the
settings for the best one Ollama has:

```sh
scripts/pick-local-model.sh --pull > .env
```

It needs `curl` and `jq`, and tells canirun.ai only your memory size and GPU
name. `--pull` downloads the models (several GB); leave it out to see the
choice first, and pass `--ram`, `--gpu` or `--vram` when detection is wrong.
`> .env` replaces your `.env`: use `>>` to keep it, after removing any model
settings it already has.

Elsewhere, [canirun.ai](https://canirun.ai/) checks your hardware in the
browser and ranks the models that fit. Pull the best one with Ollama and set
`LLM_MODEL` to its name, like `llama3.1:8b`. Without a GPU, a small
`LLM_MODEL_LIGHT` such as `llama3.2:3b` keeps summaries fast; the script sets
one for you.

Pick the embedding model before adding papers: changing it later means
re-indexing your library.

Run Ollama on your machine rather than in Docker, so it can use your GPU. It
needs no extra setup; on Linux, the `host-relay` service connects it to the
containers. Don't set `OLLAMA_HOST=0.0.0.0`: that opens Ollama, which has no
password, to your whole network.

The worker that reads your PDFs has no internet access of its own. Its
requests go through `egress-gateway`, which only lets them reach your model
server and a fixed list of metadata APIs (`EGRESS_ALLOWED_HOSTS` adds to it).

### Extras

- **Better-ordered sources** with a reranker (`RERANK_*`).
- **Several users**, signing in through any OpenID Connect provider (`OIDC_*`).
- **Email** for approvals and the weekly digest (`SMTP_*`).
- **DBLP metadata:** `docker compose --profile dblp up -d` downloads
  [dblp](https://dblp.org/)'s dump (about 1.1 GB) and builds a local index
  from it: about ten minutes and 6 GB of disk. Run it again to pick up a
  newer dump.
- **Another address** than `http://localhost`: set `CORS_ORIGINS` to it.

### Backups

Back up the `files`, `postgres_data`, `qdrant_data` and `secrets` volumes.
Keep `secrets` with `postgres_data`: the database only opens with the keys it
was created with.

## License

Amberglow is free software under the [GNU AGPL v3](LICENSE): if you run a
modified version as a service, its users are entitled to its source. The
browser extension ([`extension/`](extension/)) is under the
[MIT license](extension/LICENSE).

Contributions are welcome: see [CONTRIBUTING.md](CONTRIBUTING.md).
