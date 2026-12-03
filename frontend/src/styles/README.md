# Application styles

The app's global stylesheet, split by feature area. `App.css` imports most of
these files in cascade order; nothing is scoped to the component that owns it,
so source order is load-bearing.

| File | Covers |
|------|--------|
| `00-fonts.css` | Self-hosted webfonts. Imported by `main.tsx` and the add-in entry points, not `App.css` |
| `01-shell-and-sidebar.css` | App shell, icon rail and sidebar panel, conversation list, storage meter, error boundary |
| `02-search-and-landing.css` | New-conversation page, logo, candidate questions, content column, upload dialog, MCP and extension pages, conversation layout |
| `03-conversation.css` | Answers, citations, references, PDF viewer pane, reading mode, reading controls, shared conversations |
| `04-pdf-and-reading.css` | Drop zone, library empty states, answer loading state, detail pane chrome and tabs, references sub-panel, cite popover, annotations |
| `05-discovery.css` | Discover rows and detail pane, the library's split/sheet layout and header band, toolbar pieces, citation map |
| `06-static-pages.css` | Cookie and install banners, library upload button, selection controls, upload overlay, Zotero help |
| `07-library-chrome.css` | Share dialog and share-accept page, filter bar, menus, facets, document rows, move dialog, library toolbar, selection bar |
| `08-library-cards.css` | Paper menus, detail-pane badges, dialog animations, keyboard help, importing tray, upload progress, the library table |
| `09-upload-and-import.css` | Upload dialog, paper menus, detail-pane fields and authors, discovery split, tags, summary, notes editor, link import |
| `10-detail-pane.css` | Detail pane: reading themes, measure and per-width layouts, top-bar actions, web page and work details |
| `11-read-later-and-admin.css` | Read later, profile nudge and form, taxonomy admin, the first phone pass, discovery details, notices, trash |
| `12-mobile.css` | Phone layer: touch targets, tab bar, menus as sheets, library and reader on a phone |
| `13-notifications-and-account.css` | Notification inbox, sidebar account menu |
| `14-page-modal.css` | The page-modal shell that hosts Settings, MCP and Extension over the app |
| `15-collection-tree.css` | The collection tree in the sidebar and the breadcrumb over the list |
| `16-mobile-app.css` | Phone objects: navigation screens, throwable sheets, the paper as a sheet, the Ask screen, Discovery on a phone |
| `17-admin-console.css` | Admin console shell, KPI tiles, panels, tables, job cards, chart tokens. Imported by `AdminConsole.tsx`, not `App.css`, so it ships in the console's lazy chunk |
| `18-chat-composer.css` | New-chat composer, scope chips and picker, conversation scope line |
| `19-library-phone.css` | Library phone layer: list rows, selection dock, header, sheets |
| `20-phone-polish.css` | Phone refinements: docked follow-up, citation chips, Read action, source pane, tab bar, landscape |
| `21-shell-and-motion.css` | Boot shell skeleton, shared page motion, keycaps |
| `22-native-mobile.css` | Native-feel phone library: bottom stack, header, rows, detail sheet, one sheet shape |
| `23-settings.css` | Settings: navigation, section cards, the shared controls (button, switch, segmented choice), and its phone index and pages. Imported by `SettingsPage`, `McpServer` and `ExtensionPage` (all lazy), not `App.css`: it ships in their chunk and, as lazy CSS, still lands after the phone layers |
| `24-onboarding.css` | The first visit: first-run library additions (how-it-works steps), the first import's progress view, and the empty-library prompt on the ask screens |
| `25-discover-workspace.css` | Discovery on a desktop: the collection picker (the citation map) and the feed (scope line, column heads, one-line rows, detail sheet), plus Discover's phone tab |
| `26-library-organizer.css` | The organizer dialog: the plan being made, the review (destination rail, destination cards, paper rows, the destination menu) and what landed, with its own phone layer keyed off `.organizer--sheet` |
| `27-library-picks.css` | Discovery's top picks pinned above the library's rows: the section header, the teal pick rows and their actions, phone swipes, the pick's toast, and the pick's pane in the library's detail column |
| `28-library-search-sections.css` | The library search's sections under the papers: authors (affiliation, ORCID, follow) and matching notes and highlights, with their quick actions |
| `29-watches.css` | The watching page: its violet accent over discovery's workspace (`.dsc-*` bar, scope line, heads and rows), the cells only its tables have (sources, found, topic status), its two dialogs and row menus, the sidebar panel's additions, with its phone layer |

## Working in here

**Order matters.** Later rules override earlier ones. Do not reorder the
imports in `App.css`. If you find a rule that only works because of where it
sits, that is worth fixing at the source rather than preserving.

**Put new styles in the file for their feature area.** If a feature has no home
here, add a file at the end of the import list rather than appending to whatever
file is closest.

**Design tokens live in `../index.css`**, not here. Every colour, radius and
shadow should come from a token so both themes stay in step.

**Colour has three jobs; ink does the rest.** `--accent` is re-scoped per area
(amber Library, teal Discovery, violet Watching), and inside an area it says
only:

- *where you are*: the area's chrome tint and its active nav item;
- *what to do next*: one filled primary button per view;
- *something needs you*: small unread/new dots and live progress.

Everything else is neutral, from the role tokens in `index.css`:

| State | Token |
|-------|-------|
| Hover | `--hover-bg` background, `--text` colour, `--border-strong` border |
| Selected row, tab, chip, toggle | `--selected-bg`; keep at most one accent edge or underline as the indicator |
| Text field focused by mouse | `--field-focus` border, `--field-ring` shadow (keyboard focus keeps the accent ring from `:focus-visible`) |
| Switches, checkboxes, radios when on | `--text` fill (and `accent-color: var(--text)`) |
| Icons, numbers, labels, inline code | `--text-secondary` / `--text` |
| Counts that are not notifications | `--selected-bg` pill |
| Warnings | `--warning`, which stays amber in every area |
| Success | `--success` / `--success-text` |
| Citations in answers | ink chips, so teal belongs to Discovery alone |
| Charts and diagrams | the categorical palette in `lib/collectionColors.ts` (`lib/chartTheme.ts` `series`), never an accent |

Links in prose keep `--accent-text`. Before adding an accent, ask which of
the three jobs it does; if none, it is ink.

**Sizes come from the scales, not from padding.** `--fs-*` is a ten-step type
ladder (11, 12, 13, 14, 15, 17, 20, 24, 32, 44px; 14px is the UI default) and
`--ctl-*` is a five-step control-height ladder (22, 28, 32, 36, 40px). Every
`font-size` in this directory is a `var(--fs-*)`, and a control states its
height from `--ctl-*` with zero vertical padding rather than arriving at one by
accident. If a rule seems to need a size the ladder does not have, the size is
almost certainly not the thing that needs fixing — reach for weight, colour, or
spacing first.

**The rest of the vocabulary is tokens too.** Line heights come from `--lh-*`,
radii from `--radius-xs/sm/md/lg/xl/full`, elevation from `--shadow-sm/md/lg/xl`
and motion from `--dur-1/2/3` with `--ease-out/in/std`. Spacing has no tokens but
sits on a 2px grid: write `0.375rem`, not `0.35rem`. Text on an accent fill is
`--accent-on`, on a danger fill `--danger-on`.

**Uppercase labels have one recipe.** Mono, weight 600, tracking `0.06em`, at
`--fs-3xs` for a micro label (column heads, group and field labels) or `--fs-2xs`
for a label that heads a section. Only colour varies by role.

The one exception is deliberately relative type: code inside prose, sup/sub,
and the markdown headings inside an answer, whose base size the reader
controls through `--answer-size`. Those stay in `em` and scale with what
encloses them.

**Dark mode is a class, not an attribute.** The theme is applied as
`.theme-dark` on `<html>`, so a dark-mode rule is
`:root.theme-dark .thing { … }`. Rules written against `[data-theme="dark"]`
silently never apply.

## Where this is going

The end state is one stylesheet per component, colocated with it, so a rule
cannot be orphaned from the markup it styles. That means untangling the
order dependencies above, which is worth doing a feature area at a time as
files are touched rather than in one sweep.
