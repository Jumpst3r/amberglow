<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="brand/svg/amberglow-lockup-reversed.svg">
    <img src="brand/svg/amberglow-lockup.svg" alt="Amberglow" height="64">
  </picture>
</p>

<h3 align="center">Ask your papers. Get answers that cite the page.</h3>

<p align="center">
  Amberglow is a reference manager that reads your library with you.<br>
  Save, read and cite your papers, and ask questions answered from them.
</p>

<p align="center">
  <a href="https://amberglow.app"><img src=".github/assets/try-amberglow.svg" alt="Try it free at amberglow.app" height="52"></a>
  &nbsp;
  <a href="#install"><picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/self-host-dark.svg">
    <img src=".github/assets/self-host-light.svg" alt="Run it yourself" height="52">
  </picture></a>
</p>

<p align="center">
  <a href="https://amberglow.app"><picture>
    <source media="(prefers-reduced-motion: reduce)" srcset=".github/assets/hero-static.webp">
    <img src=".github/assets/hero.webp" alt="The Amberglow library switching between light and dark themes: a sidebar of nested collections, and a list of fifteen papers with their authors, venue, year and collection." width="100%">
  </picture></a>
</p>

<p align="center">
  <b><a href="https://amberglow.app">amberglow.app</a></b> is the hosted version, with nothing to install:<br>
  sign in with GitHub or Google and request access. Or run it yourself with Docker.
</p>

## What it does

<table>
<tr>
<td width="50%" valign="top">

**Ask your library**<br>
Questions are answered from your own papers, with the paper and page for
every claim.

</td>
<td width="50%" valign="top">

**Read and annotate**<br>
A built-in PDF reader with highlights and notes that stay with the paper.

</td>
</tr>
<tr>
<td valign="top">

**Save from the web**<br>
The browser extension for Firefox and
[Chrome](https://chromewebstore.google.com/detail/techno-rag-importer/nbjbifokonhnlkhomcgfolpkepiaefjo) saves the PDF or page you are
reading, with your own access.

</td>
<td valign="top">

**Cite in Word**<br>
The Word add-in inserts citations and the reference list, in APA, Chicago
and many other styles.

</td>
</tr>
<tr>
<td valign="top">

**Bring your library**<br>
Import from Zotero, BibTeX or RIS. Duplicates are found and merged.

</td>
<td valign="top">

**Find what to read next**<br>
See the papers yours cite and are cited by, and follow authors to hear about
their new work.

</td>
</tr>
<tr>
<td valign="top">

**Use it from your AI tools**<br>
A built-in MCP server lets assistants such as Claude search your library and
cite from it.

</td>
<td valign="top">

**Pick your models**<br>
OpenAI, any OpenAI-compatible API, or local models with Ollama when your
papers shouldn't leave your machine.

</td>
</tr>
</table>

## Install

You need [Docker](https://docs.docker.com/get-docker/) with Compose 2.24 or
newer, on Linux or macOS (on Windows, in
[WSL](https://learn.microsoft.com/windows/wsl/install)):

```sh
curl -fsSL https://raw.githubusercontent.com/Jumpst3r/amberglow/main/scripts/install.sh | sh
```

It asks which models to use (OpenAI, local models with
[Ollama](https://ollama.com/), or another OpenAI-compatible API) and a
password, then starts Amberglow and prints the address to open. Your answers
go in `~/amberglow/.env`. Run it again to update.

To skip the model question, add `--openai` (with `OPENAI_API_KEY` set) or
`--local`: `curl ... | sh -s -- --local`. Other options are at the top of
[`scripts/install.sh`](scripts/install.sh).

<details>
<summary>Install without the script</summary>

Put [`docker-compose.yml`](docker-compose.yml) in a folder with a `.env` that
names your models, start it, and open <http://localhost>:

```sh
echo "OPENAI_API_KEY=sk-..." > .env
docker compose up -d --wait
docker compose logs setup   # the password
```

In a clone of this repository, `scripts/install.sh` asks the same questions
and builds the images from source (by hand:
`docker compose up -d --build --wait`). Run it again after a `git pull`.

The installer can also download [dblp](https://dblp.org/)'s metadata for
offline lookups (see Configure below).

</details>

## Configure

Every setting is in [`.example.env`](.example.env); what you set in `.env`
wins. If a model setting is wrong, the backend's log says so at startup and
admins see a notice in the app.

- **Models:** any OpenAI-compatible API (`OPENAI_BASE_URL`, `LLM_MODEL`,
  `EMBEDDING_MODEL`), or [local models](#local-models). Choose the embedding
  model before adding papers: changing it later means re-indexing.
- **Sign-in:** one person with a password (`AMBERGLOW_PASSWORD`), or several
  through an OpenID Connect provider (`OIDC_*`), with `SIGNUP_MODE`
  (`approval`, `invite` or `open`) and admins in `ADMIN_EMAILS`.
- **Address:** port 80 of this machine only. `AMBERGLOW_PORT` changes the
  port; `AMBERGLOW_BIND=0.0.0.0` opens it to your network, and then
  `CORS_ORIGINS` must name the address people use.
- **Optional:** a reranker for better-ordered sources (`RERANK_*`), email for
  approvals and the weekly digest (`SMTP_*`), and a local dblp index
  (`docker compose --profile dblp up -d`: a 1.1 GB download, about ten
  minutes and 6 GB of disk; run it again for a newer dump).

### Local models

Run Ollama on your machine, not in Docker, so it can use your GPU. On Linux,
the `host-relay` service connects it to the containers. Don't set
`OLLAMA_HOST=0.0.0.0`: Ollama has no password, and that opens it to your
network. `--local` picks and sets up a model for you.

<details>
<summary>How the model is picked, and setting one up by hand</summary>

`scripts/pick-local-model.sh --pull --write .env` (what `--local` runs)
chooses a model that fits your machine, pulls it and writes the settings. It
asks [canirun.ai](https://canirun.ai/) which models fit, sending your memory
size and your GPU's name and memory (and your IP address, like any website).
It shows what it will send first, and lets you type the values in or name a
model yourself (`--model qwen3:8b`). Without a GPU it stays at 8B parameters
or fewer (`CPU_MAX_B`), since larger models answer too slowly on a CPU.

Answers need a context window of at least 24576 tokens, but Ollama often runs
models at 4096 and cuts longer prompts without an error. The script creates
`amberglow-<model>` with a 32768-token window and sets `LLM_CONTEXT_TOKENS`.
If you choose a model yourself, do the same (or start Ollama with
`OLLAMA_CONTEXT_LENGTH=32768`):

```sh
printf 'FROM llama3.1:8b\nPARAMETER num_ctx 32768\n' > Modelfile
ollama create amberglow-llama3.1:8b -f Modelfile
```

and set `OPENAI_BASE_URL=http://host.docker.internal:11434/v1`,
`LLM_MODEL=amberglow-llama3.1:8b`, `LLM_CONTEXT_TOKENS=32768` and
`EMBEDDING_MODEL=nomic-embed-text`. Without a GPU, a small `LLM_MODEL_LIGHT`
such as `llama3.2:3b` keeps summaries fast.

</details>

### Rootless Docker

Under rootless Docker, `host-relay` can't reach `127.0.0.1`, so the model
check says Ollama isn't reachable (`docker compose logs host-relay` says
why). `scripts/install.sh` offers to fix it.

<details>
<summary>Fix it by hand</summary>

Two Docker settings let the containers reach Ollama through rootlesskit's
gateway, `10.0.2.2`:

```sh
mkdir -p ~/.config/systemd/user/docker.service.d
printf '[Service]\nEnvironment=DOCKERD_ROOTLESS_ROOTLESSKIT_DISABLE_HOST_LOOPBACK=false\n' \
  > ~/.config/systemd/user/docker.service.d/amberglow-host-loopback.conf
# and in ~/.config/docker/daemon.json:  "host-gateway-ip": "10.0.2.2"
systemctl --user daemon-reload && systemctl --user restart docker
docker compose up -d
```

`.env` stays as it is. Every container of that Docker can then reach your
machine's `127.0.0.1`, not only Ollama. The address is for rootlesskit's
default network driver, slirp4netns; with another
(`DOCKERD_ROOTLESS_ROOTLESSKIT_NET`) it may differ.

</details>

## Back up

Back up the `files`, `postgres_data`, `qdrant_data` and `secrets` volumes.
Keep `secrets` with `postgres_data`: the database only opens with the keys it
was created with.

## More

[CONTRIBUTING.md](CONTRIBUTING.md) covers bug reports, tests and pull
requests; [SECURITY.md](SECURITY.md) covers reporting a vulnerability and
running your own instance safely; [CHANGELOG.md](CHANGELOG.md) lists each
release.

Amberglow is free software under the [GNU AGPL v3](LICENSE): if you run a
modified version as a service, its users are entitled to its source. The
browser extension ([`extension/`](extension/)) is under the
[MIT license](extension/LICENSE).
