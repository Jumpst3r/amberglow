# Amberglow web app

React + TypeScript + Vite. The same build also serves the Word add-in's pages
(`addins/`, `src/addins/`).

```sh
npm ci
npm run dev     # dev server; proxies /api to the backend on localhost:8080
npm run lint
npm test
npm run build   # type-check and build into dist/
```

The build downloads the CSL citation styles pinned in `csl-styles.lock.json`
(`vite-plugin-csl-styles.ts`) and writes the third-party license notices
(`vite-plugin-licenses.ts`).

A deployment adds its own pages and settings through `src/ext.tsx` and
`src/legalLinks.ts`, without editing the app; see the repository's `CLAUDE.md`.
