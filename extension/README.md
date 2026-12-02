# Amberglow Importer (Browser Extension)

One-click import of the PDF currently open in your browser into your
Amberglow library.

## Install

Install **Amberglow Importer** from the
[Chrome Web Store](https://chromewebstore.google.com/detail/techno-rag-importer/nbjbifokonhnlkhomcgfolpkepiaefjo)
(Chrome, Edge, Brave and other Chromium browsers).

## Install from source (development)

### Chrome / Edge / Brave (Manifest V3)
1. Visit `chrome://extensions`.
2. Enable **Developer mode** (toggle, top right).
3. Click **Load unpacked** and select this `extension/` directory.

### Firefox (temporary install)
1. Visit `about:debugging#/runtime/this-firefox`.
2. Click **Load Temporary Add-on…**.
3. Select `extension/manifest.json`.

> Firefox temporary add-ons are removed on browser restart. The released
> build is signed by Mozilla and installed from
> https://amberglow.app/downloads/firefox/amberglow-importer.xpi (see the
> Firefox section of `STORE.md`).

## Configure

1. In your Amberglow library, open **Browser Extension** in the sidebar
   and click **Generate Token**. Copy the **setup key** (starts with
   `trk_`, shown only once) — it bundles your server URL and access
   token into a single string.
2. Right-click the extension toolbar icon → **Options** (or click the
   gear icon in the popup).
3. Paste the setup key into the single field and click
   **Save & connect**.

## Site access and privacy

The extension requests no access to websites at install. It reads nothing
and sends nothing while you browse: no request is made to any site until you
save from it.

- **Toolbar icon / shortcut**: the click lets the extension look at the
  current tab once (`activeTab`). It checks whether the page is a PDF, or a
  landing page that declares one (`citation_pdf_url`). This is a local check
  with no network request.
- **First save from a site**: the browser asks you to allow access to that
  site, so the PDF can be downloaded with your cookies. It asks once per
  site.
- **Saving a web page**: when the tab is not a PDF and doesn't link to one,
  the popup offers to save the page itself. On Save, the extension reads the
  page as you see it (hidden elements, scripts and embedded frames are left
  out) and inlines the images the page itself can load (same site, or served
  with CORS; at most 40, re-encoded to JPEG where needed). It needs no site
  access for this: the click that opened the popup is enough. The library
  keeps it as a web page, under its address and dated today, and turns it
  into a PDF on the server without loading anything the page references.
  No print dialog, and no `debugger` permission: Chrome's direct
  print-to-PDF needs one, with a warning banner, and Firefox's writes only
  to disk.
- **HTTPS only**: the extension can only ever be granted HTTPS sites. PDFs
  served over plain HTTP have to be downloaded and uploaded by hand.
- **Options → Site access**: optionally allow all HTTPS sites, so the link
  menu and shortcut never need to ask.
- **No notifications**: saves started from the shortcut or the link menu
  report progress and the result on the toolbar icon (badge and tooltip).
- **No web-page channel**: no website, your library included, can talk to
  the extension or ask it to fetch anything. It has no content scripts. The
  library's Discover and link imports go through the library's server.

See `STORE.md` for the Chrome Web Store permission justifications and the
privacy disclosure.

## Use

Open a direct PDF in a tab, click the extension icon, then choose the
destination in the collection tree. Parent collections and their nested
sub-collections are both valid destinations; use the chevron to collapse a
branch or search when your library is large. Select a destination first if
you want **New sub-collection** to create one inside it, then hit **Save to
Amberglow**. The PDF is fetched with your browser session (so paywalled /
VPN-gated PDFs work) and ingested into your library exactly like a manual
upload — including DBLP enrichment and metadata inference.

### Suggested destination

While the popup loads, it asks your library which of your collections the
page's paper belongs in (from the tab title and, on publisher pages, the
`citation_*` meta tags). With **Default destination: Auto** in the options page,
the best fit is pre-selected and marked **Suggested**; clicking any row
overrides it. A collection shared with you by someone else is never
pre-selected: it appears as a card warning that everyone with access will be
able to open the PDF, and is used only if you click it.

The keyboard shortcut and the **Save linked PDF to Amberglow** link menu use the same
option: *Auto* lets the library choose (it files only into your own
collections, and only if your library's auto-filing setting is *File
automatically*), *Last collection used*, or *Library root*.

Keys generated before this feature lack the `collections:suggest` scope; the
popup then skips the suggestion and lets the import worker decide. Generate a
new key to get pre-selection.

## Files

- `manifest.json` — MV3 manifest (Chrome + Firefox). `tools/pack_chrome.py`
  and `tools/pack_firefox.py` build the Chrome Web Store zip and the Firefox
  zip for Mozilla signing into `dist/`; `tools/release_firefox.py` publishes
  a signed Firefox build on the site. Store steps are in `STORE.md`.
- `background.js` — service worker; downloads the PDF, or captures the page,
  and POSTs to `/api/user/extension-import` (`kind=web_page` for a page).
- `popup.html` / `popup.js` — toolbar popup with the collection picker.
- `options.html` / `options.js` — server URL + token setup.

## Icons and store images

`icons/` and `store-assets/icon128.png` hold the brand mark; they are written by
`brand/build.py` (16 px uses the small-size cut). Store screenshots and promo
tiles are in `store-assets/` and are generated by `tools/store-assets/build.sh`.
