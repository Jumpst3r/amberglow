# Citation styles and locale

The files in `styles/` and `locales/` are copied unmodified from the Citation
Style Language project and are licensed under the Creative Commons
Attribution-ShareAlike 3.0 License (https://creativecommons.org/licenses/by-sa/3.0/).
Each file names its own authors in its `<info>` block.

| File | Upstream | Source commit |
|---|---|---|
| `styles/apa.csl` | `apa.csl` | citation-style-language/styles@2e9355847fef |
| `styles/ieee.csl` | `ieee.csl` | citation-style-language/styles@2e9355847fef |
| `styles/acm.csl` | `association-for-computing-machinery.csl` | citation-style-language/styles@2e9355847fef |
| `styles/mla.csl` | `modern-language-association.csl` | citation-style-language/styles@2e9355847fef |
| `styles/chicago.csl` | `chicago-author-date.csl` | citation-style-language/styles@2e9355847fef |
| `styles/chicago-notes.csl` | `chicago-notes-bibliography.csl` | citation-style-language/styles@bcae404e9f81 |
| `styles/harvard.csl` | `harvard-cite-them-right.csl` | citation-style-language/styles@bcae404e9f81 |
| `styles/vancouver.csl` | `nlm-citation-sequence.csl` | citation-style-language/styles@bcae404e9f81 |
| `styles/nature.csl` | `nature.csl` | citation-style-language/styles@bcae404e9f81 |
| `styles/science.csl` | `science.csl` | citation-style-language/styles@bcae404e9f81 |
| `styles/cell.csl` | `cell.csl` | citation-style-language/styles@bcae404e9f81 |
| `styles/plos.csl` | `plos.csl` | citation-style-language/styles@bcae404e9f81 |
| `styles/lancet.csl` | `the-lancet.csl` | citation-style-language/styles@bcae404e9f81 |
| `styles/ama.csl` | `american-medical-association.csl` | citation-style-language/styles@bcae404e9f81 |
| `styles/acs.csl` | `american-chemical-society.csl` | citation-style-language/styles@bcae404e9f81 |
| `styles/aps.csl` | `american-physics-society.csl` | citation-style-language/styles@bcae404e9f81 |
| `styles/annual-reviews.csl` | `annual-reviews.csl` | citation-style-language/styles@bcae404e9f81 |
| `styles/elsevier-harvard.csl` | `elsevier-harvard.csl` | citation-style-language/styles@bcae404e9f81 |
| `styles/elsevier-numeric.csl` | `elsevier-with-titles.csl` | citation-style-language/styles@bcae404e9f81 |
| `styles/springer-author-date.csl` | `springer-basic-author-date.csl` | citation-style-language/styles@bcae404e9f81 |
| `styles/springer-numeric.csl` | `springer-basic-brackets.csl` | citation-style-language/styles@bcae404e9f81 |
| `styles/asa.csl` | `american-sociological-association.csl` | citation-style-language/styles@bcae404e9f81 |
| `styles/apsa.csl` | `american-political-science-association.csl` | citation-style-language/styles@bcae404e9f81 |
| `styles/oscola.csl` | `oscola.csl` | citation-style-language/styles@bcae404e9f81 |
| `locales/locales-en-US.xml` | `locales-en-US.xml` | citation-style-language/locales@a89adece4101 |
| `locales/locales-en-GB.xml` | `locales-en-GB.xml` | citation-style-language/locales@14940e56f7c7 |
| `locales/locales-de-DE.xml` | `locales-de-DE.xml` | citation-style-language/locales@14940e56f7c7 |
| `locales/locales-fr-FR.xml` | `locales-fr-FR.xml` | citation-style-language/locales@14940e56f7c7 |
| `locales/locales-es-ES.xml` | `locales-es-ES.xml` | citation-style-language/locales@14940e56f7c7 |
| `locales/locales-it-IT.xml` | `locales-it-IT.xml` | citation-style-language/locales@14940e56f7c7 |
| `locales/locales-pt-BR.xml` | `locales-pt-BR.xml` | citation-style-language/locales@14940e56f7c7 |
| `locales/locales-nl-NL.xml` | `locales-nl-NL.xml` | citation-style-language/locales@14940e56f7c7 |
| `locales/locales-zh-CN.xml` | `locales-zh-CN.xml` | citation-style-language/locales@14940e56f7c7 |
| `locales/locales-ja-JP.xml` | `locales-ja-JP.xml` | citation-style-language/locales@14940e56f7c7 |

Every other style of the project (about 10,900, journals included) is served by
the app from `/csl/<commit>/`, unmodified and under the same licence: the build
downloads the styles repository at the commit pinned in
`frontend/csl-styles.lock.json` (see `vite-plugin-csl-styles.ts`). A bundled
style renders without fetching anything; to bundle one, as below.

To add a style, copy an *independent* style (one without an
`independent-parent` link) from https://github.com/citation-style-language/styles
into `styles/` and list it in `DOCUMENT_STYLES` in `index.ts` (and in `STYLES`
as well to offer it in the app's Cite popover). Update a style by
re-copying it; do not edit these files in place, since a modified style must be
shared under the same licence.

Citations are rendered with citeproc-js (https://github.com/Juris-M/citeproc-js),
© Frank Bennett, used under the Common Public Attribution License. The Cite
popover credits both.
