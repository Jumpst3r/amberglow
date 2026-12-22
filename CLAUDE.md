# Amberglow

A reference library with retrieval-augmented answers over the user's own
papers. Go backend (gin, Postgres, Qdrant, golang-migrate) in `backend/`,
React + Vite + TypeScript web app in `frontend/`, browser extension in
`extension/`, Word add-in under `frontend/addins/`. `docker-compose.yml` runs
the whole stack.

## Build and test

```sh
cd backend && go build ./... && go vet ./... && go test ./...
cd frontend && npm ci && npm run lint && npm test && npm run build
```

CI runs the full suite on every pull request. Locally, run the build, vet,
lint and the tests for what you changed. Run everything locally only for
migrations, wide refactors, or hosted code combined with core changes that
aren't synced yet.

Database tests need `TEST_POSTGRES_URL` (they skip without it). Each backend
package creates its own test database, so that role needs `CREATEDB`.

## Core and deployment extensions

The core must build, pass its tests and run with no deployment-specific code.
A deployment adds itself without editing core files:

- **Backend:** package `ext` (`OnAPI` route hooks, `OnEngine` middleware
  hooks, `Signup` policy, `Consent` gate, `RecordAnalytics`), plus function
  variables such as `middleware.ClientAddrResolver`, `db.FallbackAvatarURL`,
  `aiprovider.ConfigureFunc`, `aiusage.DefaultRates`, `blob.ConfigureStore`,
  `email.ConfigureSender`, `email.LegalPages`, `auth.ConfigureProviders`,
  `netegress.ExtraHosts` and the `workerwake` hooks. A sign-in provider can
  implement `auth.AccountKeys` (login-keyed accounts) and
  `auth.CallbackAliases`.
  A deployment sets them from an `init()` in a file of its own beside
  `cmd/<binary>/main.go`.
- **Frontend:** `src/ext.tsx` picks up `src/hosted/index.tsx` at build time
  through `import.meta.glob`; every slot of `HostedApp` is optional and empty
  without it. `src/legalLinks.ts` works the same way. `vite.config.ts` serves
  and copies `src/hosted/public/` over `public/`, and adds
  `src/hosted/head.html` to `index.html`, when they exist.

So never import from `hosted/` in core code, and keep new deployment-only
behaviour behind one of these hooks rather than a flag in core.

## Core defaults

- **Auth:** single-user password (`AMBERGLOW_PASSWORD` / `_FILE`, user id
  `owner`, made admin), or generic OIDC for multi-user (`OIDC_*`,
  `ADMIN_EMAILS` matches verified emails only, `SIGNUP_MODE` =
  approval | invite | open). Sharing is refused in single-user mode
  (`middleware.SingleUser`).
- **Models:** any OpenAI-compatible API (`OPENAI_BASE_URL`, `LLM_MODEL`,
  `EMBEDDING_*`); the reranker (`RERANK_*`) is optional and retrieval falls
  back without it.
- **Storage:** local disk (`STORAGE_DIR`, the compose volume `files`).
- **Email:** SMTP (`SMTP_*`), optional.
- **AI credits:** optional monthly allowance per account, counted in what
  calls cost (`USER_MONTHLY_AI_CREDITS`, `SIGNUP_AI_CREDITS`,
  `INVITE_SIGNUP_AI_CREDITS`; needs `AI_PRICING_JSON`). Every model call
  holds its worst-case cost first (`aiusage.Hold`): a new call path must too.
  "Used up" means too little is left for one answer (`aiusage.AnswerReserveMicros`),
  the same test the answer's hold makes. A route that cannot work without the
  model sets `Limit.Credits` so the door refuses it; one with a use without it
  (uploads are stored as `embedding_skipped = 'ai_credits'` and indexed later,
  discovery keeps its feed) leaves the gate off and copes with the refusal.
- **No built-in admin:** a self-hoster without `ADMIN_USERS`/`ADMIN_EMAILS`
  has no admin besides the single-user owner. Don't add a fallback username.

## Rules

- **Licenses:** core is AGPL-3.0 (`LICENSE`); `extension/` is MIT. After
  changing Go dependencies run `backend/scripts/third-party-notices.sh`; the
  frontend's notices are built by `vite-plugin-licenses.ts`. Never guess a
  license: read the package's LICENSE file.
- **No third-party data in the repo:** DBLP data is downloaded by the operator
  (`DBLP_DUMP_FILE`). Test fixtures may use real bibliographic metadata
  (titles, authors, venues, identifiers), but never abstracts, full text or
  PDFs: those must be generated or freely licensed.
- **Legacy identifiers stay:** the `techno-rag`/`technorag` localStorage and
  IndexedDB names, Word document tags (`technorag:cite:`), the Word add-in
  IDs and the drag MIME types are read from users' existing browsers and
  documents. Renaming them loses user data.
- **Migrations** are numbered files in `backend/db/migrations/`, additive and
  with a working `down`. They run on startup against live data.
- **Trash:** every read of `documents` needs a `deleted_at` guard; a test
  scans the code for it, including deployment code.
- The Go module path is `github.com/Jumpst3r/amberglow/backend`.
