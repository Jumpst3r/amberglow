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

You need [Docker](https://docs.docker.com/get-docker/). On Linux or macOS (on
Windows, in [WSL](https://learn.microsoft.com/windows/wsl/install)):

```sh
curl -fsSL https://raw.githubusercontent.com/Jumpst3r/amberglow/main/scripts/install.sh | sh
```

It asks where answers should come from: OpenAI (with your API key), local
models with [Ollama](https://ollama.com/) (it picks them for your hardware
and downloads them), or another OpenAI-compatible API. It also asks which
password you'll sign in with (or generates one) and whether to download
[dblp](https://dblp.org/)'s metadata for offline lookups. It writes your
answers to `~/amberglow/.env`, starts Amberglow there, checks that the models
answer, and prints its address. Run it again to update; your settings are kept.

To answer the question up front, pass `--openai` (with `OPENAI_API_KEY` set)
or `--local`: `curl ... | sh -s -- --local`. `--dir`, `--port` and
`--version` are there too; see the top of
[`scripts/install.sh`](scripts/install.sh).

### Without the installer

Put [`docker-compose.yml`](docker-compose.yml) in a folder, with a `.env`
beside it naming your models, and start it:

```sh
echo "OPENAI_API_KEY=sk-..." > .env
docker compose up -d --wait
docker compose logs setup   # the password
```

Then open <http://localhost>.

### From a clone

In a clone of this repository, `scripts/install.sh` asks the same questions,
writes `.env` beside the clone's `docker-compose.yml`, builds the images from
its source and starts them. Run it again after a `git pull`. (By hand:
`docker compose up -d --build --wait`.)

## Self-hosting

Every setting is listed in [`.example.env`](.example.env). Anything you put
in `.env` wins, including your own `AMBERGLOW_PASSWORD`. Amberglow listens on
port 80 of this machine only: `AMBERGLOW_PORT` moves it, and
`AMBERGLOW_BIND=0.0.0.0` opens it to your network (then set `CORS_ORIGINS` to
the address people use).

If a model setting is wrong (a bad key, a model Ollama hasn't pulled), the
backend's log says so when it starts, and so does a notice for admins in the
app.

### Local models

The installer's `--local` runs
[`scripts/pick-local-model.sh`](scripts/pick-local-model.sh), which you can
also run yourself in a clone, on Linux or macOS:

```sh
scripts/pick-local-model.sh --pull --write .env
```

It asks [canirun.ai](https://canirun.ai/)'s API which models fit your
memory and GPU, pulls the best one Ollama has, and sets the models in `.env`,
keeping the rest of the file. canirun.ai gets only your memory size in GB and
your GPU's (or Apple chip's) name and memory size, and, like any website,
your IP address. In a terminal it first asks whether to detect these, to let
you type them in (`--no-detect` with `--ram`, `--gpu`, `--vram`), or to skip
canirun.ai and use a model you name (`--model qwen3:8b`), and it shows what
it will send before sending it. Without `--pull` it shows its choice first.
On a machine without a GPU Ollama can use, it picks among models of 8B
parameters or fewer (`CPU_MAX_B`): on a CPU, a larger model reads an answer's
prompt so slowly that the answer runs out of time.

Ollama runs models with a small context window unless told otherwise (often
4096 tokens) and cuts longer prompts short without an error, but an answer's
prompt holds many passages of your papers: it needs at least 24576 tokens. So
the script also creates `amberglow-<model>`, the same model with a
32768-token window (`--context`), and sets `LLM_CONTEXT_TOKENS`, so Amberglow
answers a question about whole papers from their full text only when they
fit. If you pick a model yourself,
do the same (or start Ollama with `OLLAMA_CONTEXT_LENGTH=32768`):

```sh
printf 'FROM llama3.1:8b\nPARAMETER num_ctx 32768\n' > Modelfile
ollama create amberglow-llama3.1:8b -f Modelfile
```

and set `OPENAI_BASE_URL=http://host.docker.internal:11434/v1`,
`LLM_MODEL=amberglow-llama3.1:8b`, `LLM_CONTEXT_TOKENS=32768` and
`EMBEDDING_MODEL=nomic-embed-text`. Without a GPU, a small `LLM_MODEL_LIGHT`
such as `llama3.2:3b` keeps summaries fast. [canirun.ai](https://canirun.ai/)
also ranks models for your hardware in the browser.

Pick the embedding model before adding papers: changing it later means
re-indexing your library.

Run Ollama on your machine rather than in Docker, so it can use your GPU. It
needs no extra setup; on Linux, the `host-relay` service connects it to the
containers. Don't set `OLLAMA_HOST=0.0.0.0`: that opens Ollama, which has no
password, to your whole network.

#### Rootless Docker

Rootless Docker keeps its containers' network in a namespace of its own, so
`host-relay` can't connect them to a server on `127.0.0.1` (the model check
says Ollama isn't reachable, and `docker compose logs host-relay` says why).
They reach it through rootlesskit's gateway, `10.0.2.2`, once Docker allows
it. `scripts/install.sh` offers to make these changes; by hand:

```sh
mkdir -p ~/.config/systemd/user/docker.service.d
printf '[Service]\nEnvironment=DOCKERD_ROOTLESS_ROOTLESSKIT_DISABLE_HOST_LOOPBACK=false\n' \
  > ~/.config/systemd/user/docker.service.d/amberglow-host-loopback.conf
# and in ~/.config/docker/daemon.json:  "host-gateway-ip": "10.0.2.2"
systemctl --user daemon-reload && systemctl --user restart docker
docker compose up -d
```

`.env` stays as it is. Every container of that Docker can then reach the
services on your machine's `127.0.0.1`, not only Ollama. This is for
rootlesskit's default network driver, slirp4netns; with another
(`DOCKERD_ROOTLESS_ROOTLESSKIT_NET`) the address may differ.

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
  newer dump. The installer runs it when you choose dblp (or pass `--dblp`),
  and again on each update.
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
