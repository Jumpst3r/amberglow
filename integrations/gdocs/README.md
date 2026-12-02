# Amberglow for Google Docs

An Apps Script add-on that cites papers from your Amberglow library in a
Google Doc and keeps the bibliography in step.

The sidebar frames the citation pane your instance serves at
`/addins/gdocs/` (the same pane as the Word add-in, with the same citation
engine as the web app). That pane cannot edit the document, so it sends each
edit to the sidebar, which runs the matching function in `Code.js`.

- Citations are named ranges `technorag:cite:<id>`; the bibliography is the
  named range `technorag:bib`.
- Which papers each citation cites, their CSL-JSON and the chosen style are
  kept in the document's properties, so they travel with the document. A
  co-author without access to your library can still restyle and refresh.
- Your add-in key is kept in your own Apps Script user properties, never in
  the document.
- Nothing in `Code.js` calls the network; the pane talks to your instance
  directly. The only scopes are the current document and the sidebar.

## Install

1. In Amberglow, open **Settings → Word & Google Docs** and create a key.
2. In a Google Doc, open **Extensions → Apps Script**. Replace the default
   `Code.gs` with `Code.js`, add `Sidebar.html` and `Setup.html` as HTML
   files, and (under Project Settings, "Show appsscript.json") replace the
   manifest with `appsscript.json`. Or push the folder with
   [clasp](https://github.com/google/clasp): `clasp create --type docs`, then
   `clasp push`.
3. Reload the document and choose **Extensions → Amberglow → Open citations**.
   Enter your instance's address (`https://…`, no path), then paste the key.

Keep that document as a template: **File → Make a copy** carries the add-on
with it. To skip the address prompt for everyone using your copy, set a
script property `INSTANCE_URL` under Project Settings.

**Updating:** copy `Code.js` and `Sidebar.html` in again whenever they change.
The pane is served by your instance and updates by itself; an older sidebar
does not relay functions added since (jumping to a citation, unlinking), and
the pane reports that Google Docs did not answer.

To use it across all your documents without copying, deploy it as an editor
add-on (Deploy → Test deployments, or publish it privately to your Google
Workspace domain through the Marketplace SDK).

## Tests

```
node --test integrations/gdocs/code.test.mjs
```
