<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="brand/svg/amberglow-lockup-reversed.svg">
    <img src="brand/svg/amberglow-lockup.svg" alt="Amberglow" height="64">
  </picture>
</p>

<h3 align="center">Answers from your papers. Modern reference management.</h3>

<p align="center">
  Amberglow is a modern reference / bibliography manager.<br>
  Save, read and cite your papers, and ask questions about your research collection.
</p>

<p align="center">
  <a href="https://amberglow.app"><img src=".github/assets/try-amberglow.svg" alt="Try it now at amberglow.app" height="34"></a>
  &nbsp;
  <a href="#install"><picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/self-host-dark.svg">
    <img src=".github/assets/self-host-light.svg" alt="Run it yourself" height="34">
  </picture></a>
</p>

<p align="center">
  <a href="https://amberglow.app"><picture>
    <source media="(prefers-reduced-motion: reduce) and (prefers-color-scheme: dark)" srcset=".github/assets/hero-static-dark.webp">
    <source media="(prefers-reduced-motion: reduce)" srcset=".github/assets/hero-static-light.webp">
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/hero-dark.webp">
    <img src=".github/assets/hero-light.webp" alt="Asking a collection a question in Amberglow: the question is typed, the answer cites its sources, and clicking a citation opens the paper's PDF beside it at the cited passage, then a second citation scrolls the PDF to page 3." width="100%">
  </picture></a>
</p>

<p align="center"><sub>
  The recording shows pages and passages of papers under CC BY:
  <a href="https://arxiv.org/abs/2109.00373">Memory Based Video Scene Parsing</a> (Jin, Yu, Su, Yuan and Wang),
  <a href="https://arxiv.org/abs/2402.19250">Feature Boosting with Efficient Attention for Scene Parsing</a> (Bawa, Sharma and Cuzzolin),
  <a href="https://arxiv.org/abs/2203.16168">FLOAT</a> (Singh, Gupta, Shenoy and Sarvadevabhatla), all
  <a href="https://creativecommons.org/licenses/by/4.0/">CC BY 4.0</a>, and
  <a href="https://arxiv.org/abs/1411.4101">Deep Deconvolutional Networks for Scene Parsing</a> (Mohan),
  <a href="https://creativecommons.org/licenses/by/3.0/">CC BY 3.0</a>.
</sub></p>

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
[WSL](https://learn.microsoft.com/windows/wsl/install)).

<details>
<summary>Quick Install</summary>

```sh
curl -fsSL https://github.com/Jumpst3r/amberglow/releases/latest/download/install.sh | sh
```

This runs the installer of the newest release. To check it before running it:

```sh
curl -fsSLO https://github.com/Jumpst3r/amberglow/releases/latest/download/install.sh
curl -fsSLO https://github.com/Jumpst3r/amberglow/releases/latest/download/SHA256SUMS
sha256sum --check --ignore-missing SHA256SUMS && sh install.sh
```

(On macOS, `shasum -a 256 --check --ignore-missing SHA256SUMS`.)

The installer checks the files it downloads against the release's
`SHA256SUMS`. It can also download [dblp](https://dblp.org/)'s metadata for
offline lookups (see [`.example.env`](.example.env)).

</details>

Put a release's `docker-compose.yml` in a folder with a `.env` that names your
models, start it, and open <http://localhost>:

```sh
curl -fsSLO https://github.com/Jumpst3r/amberglow/releases/latest/download/docker-compose.yml
echo "OPENAI_API_KEY=sk-..." > .env
docker compose up -d --wait
docker compose logs setup   # the password
```

It runs that release's images (`AMBERGLOW_VERSION` picks another).

### Verify the images

The images of every release after v0.2.0 are signed with
[Sigstore](https://www.sigstore.dev/)
by the release workflow of this repository, with no long-lived key. Check one
with [cosign](https://docs.sigstore.dev/cosign/system_config/installation/)
before you run it:

```sh
cosign verify ghcr.io/jumpst3r/amberglow-api:<version> \
  --certificate-identity-regexp '^https://github\.com/Jumpst3r/amberglow/\.github/workflows/release\.yml@refs/heads/main$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

The same works for `amberglow-worker`, `amberglow-gateway`,
`amberglow-dblp-index` and `amberglow-frontend`. Verification fails for an image
that this workflow did not sign, including any older release.

## Configure

See [`.example.env`](.example.env).

### Local models

Use `scripts/pick-local-model.sh --pull --write .env` to choose a model that fits your machine. Uses [canirun.ai](https://canirun.ai/).

## Back up

Back up the `files`, `postgres_data`, `qdrant_data` and `secrets` volumes.

## More

[CONTRIBUTING.md](CONTRIBUTING.md) covers bug reports, tests and pull
requests; [SECURITY.md](SECURITY.md) covers reporting a vulnerability and
running your own instance safely; [CHANGELOG.md](CHANGELOG.md) lists each
release.

Amberglow is free software under the [GNU AGPL v3](LICENSE): if you run a
modified version as a service, its users are entitled to its source. The
browser extension ([`extension/`](extension/)) is under the
[MIT license](extension/LICENSE).
