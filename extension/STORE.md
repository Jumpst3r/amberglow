# Store submissions (Chrome Web Store, Firefox Add-ons)

What to enter in the Developer Dashboard for **Amberglow Importer**, and
what to check before submitting.

Build the upload with:

```sh
python3 extension/tools/pack_chrome.py
# → extension/dist/techno-rag-importer-chrome-<version>.zip
```

The zip holds only the runtime files. It drops the Firefox-only manifest keys
(`browser_specific_settings`, `background.scripts`).

---

## Store listing tab

**Name:** Amberglow Importer

**Summary** (manifest `description`, max 132 characters):
Save the PDF you are reading to your Amberglow library in one click, using your own browser access.

**Description:**

> Amberglow Importer saves research papers to your Amberglow library
> without downloading and re-uploading them.
>
> Open a paper, click the toolbar icon, pick a collection and save. The PDF
> is downloaded with your own browser session, so papers you can read
> through your university, VPN or a subscription can be saved too.
>
> - Works on PDF tabs, and on publisher and preprint pages that link to
>   their PDF (for example arXiv abstract pages).
> - Suggests the collection a paper fits best. You can always pick another.
> - Right-click a PDF link to save it without opening it.
> - Keyboard shortcut: Ctrl+Shift+S (Mac: Ctrl+Shift+S).
>
> Privacy: the extension asks for no access to websites when you install
> it, and it reads nothing while you browse. It looks at a page only after
> you click the icon or press the shortcut. The first time you save from a
> site, your browser asks you to allow that site. Data goes only to your
> own Amberglow library.
>
> Needs an Amberglow account: create a setup key under Browser Extension in
> your library and paste it into the extension's options.

**Category:** Tools (or Education)

**Language:** English

**Graphics:** in `extension/store-assets/`. Regenerate them with
`extension/tools/store-assets/build.sh` (Docker). It captures the real popup
against a mock library, and reuses the landing page
screenshots and the DM Sans font.

| Dashboard field | File |
|---|---|
| Store icon (128×128) | `icon128.png`: the brand mark with the 16 px margin the store asks for (from `brand/build.py`); `icons/icon128.png` is the same mark without the margin |
| Screenshots (1280×800, upload in this order) | `screenshot-1-save.png`, `screenshot-2-collections.png`, `screenshot-3-library.png` |
| Small promo tile (440×280) | `promo-small-440x280.png` |
| Marquee promo tile (1400×560, optional) | `promo-marquee-1400x560.png` |

Screenshots and tiles are saved without an alpha channel, as the store
requires.

**Homepage URL:** https://amberglow.app

**Support URL:** a contact page, or `mailto:privacy@amberglow.app`
(replace with a support address if you have one)

---

## Privacy practices tab

### Single purpose

> Save the PDF or web page the user is reading, or a PDF link they choose,
> to their own Amberglow library. The PDF is downloaded with the user's own
> browser access; a web page is saved as the user sees it.

### Permission justifications

| Permission | Justification to paste |
|---|---|
| `activeTab` | When the user clicks the toolbar icon or presses the shortcut, the extension reads the current tab's URL and title to save that page's PDF, or the page itself when it is not a PDF. It has no access to tabs the user has not invoked it on. |
| `scripting` | Runs only in the tab the user invoked the extension on (via activeTab), after the click. It checks whether the page is a PDF and reads the page's citation meta tags (title, authors, link to the PDF) so the right file is saved and a collection can be suggested. When the page is not a PDF and the user clicks Save, it reads the page's visible text and the images the page can load, to save the page as a web page in the user's library. The extension has no content scripts and runs nothing on pages the user has not invoked it on. |
| `storage` | Stores the user's library address, access key and preferences in local extension storage on the device. |
| `contextMenus` | Adds "Save linked PDF to Amberglow" to the right-click menu on links. |
| Host permissions (optional: `https://*/*` only) | Not requested at install. They are requested at runtime, one HTTPS site at a time, when the user first saves a PDF from that site. The extension never asks for access to plain-HTTP sites. The extension needs this to download the PDF with the user's own cookies (institutional or subscription access). Users can choose to allow all sites from the options page. The extension makes no request to a site the user has not saved from. |

### Remote code

**No, I am not using remote code.** All JavaScript is in the package. It uses
no `eval`, no remote scripts and no remotely loaded WebAssembly.

### Data usage

Tick these, and leave every other category unticked:

| Category | What it is | When |
|---|---|---|
| Authentication information | The library access key from the setup key, stored on the device and sent as a bearer token to the user's library | Every request to the library |
| Web history | Only the URL of a page the user invokes the extension on (sent to suggest a collection) and of each PDF they save (kept as the paper's source). No browsing history is recorded: nothing is read or sent for pages the user does not invoke the extension on | Only when the popup is opened on a page, or on save |
| Website content | The PDF being saved, or the content of the web page being saved (its visible text and images); the page's title, authors, site, date, abstract, venue and year from its meta tags | Only on save, or when the popup is opened |

Not collected: personally identifiable info, health, financial, personal
communications, location, user activity (no clicks, keystrokes or scrolling
are recorded).

Certify all three:

- I do not sell or transfer user data to third parties, outside of the
  approved use cases.
- I do not use or transfer user data for purposes that are unrelated to my
  item's single purpose.
- I do not use or transfer user data to determine creditworthiness or for
  lending purposes.

### Privacy policy URL

https://amberglow.app/privacy

#### Does the existing policy work?

Mostly. The version in `frontend/src/components/PrivacyPolicy.tsx`
(effective 15 November 2026) already:

- names the browser extension in its scope ("Who we are");
- lists PDFs imported through the extension and the URLs they come from
  ("Your library");
- covers the keys created for the extension, stored only as hashes and
  revocable;
- says data is not sold, there are no ads or third-party analytics, and
  papers are not used to train AI models;
- lists the service providers (Azure), retention, deletion, export and a
  contact address.

It also has a "Browser extension" entry, after "Your library", that says
what the extension reads from pages, when, and where its key is stored. The
entry was added for the store review without a `db.PrivacyVersion` bump: it
describes existing processing more precisely and adds none.

Two things to check before submitting:

1. **The page returned HTTP 403 to an automated fetch.** If a bot filter
   (for example Cloudflare) blocks non-browser clients, check that the page
   loads in a normal browser without signing in, and that nothing blocks
   Google's reviewers. A policy URL that doesn't load is a common reason for
   rejection.
2. **Distribution regions.** The policy and the Terms say Amberglow is not
   offered in the EU, EEA or UK. Set **Distribution → Regions** to match
   (for example Switzerland only), or the listing contradicts the policy.

---

## Distribution tab

- **Visibility:** Public, or Unlisted while you test. Unlisted is still
  reviewed, but the extension is reachable only by its link.
- **Regions:** match the Terms (see point 2 above).

---

## After the first review

- Note the extension ID the store assigns. Restrict the backend CORS rule
  in `backend/cmd/api/main.go` to that ID instead of any
  `chrome-extension://` origin (SEC-15 in
  `docs/security/sec-review-26.md`).
- Bump `version` in `manifest.json` for every upload; the store rejects a
  version it has already seen.

---

# Firefox: self-distribution

Firefox users install the extension from amberglow.app, not from the
Firefox Add-ons site (AMO). Mozilla still has to sign every build, so each
release is uploaded to AMO as **unlisted** ("On your own"). AMO signs it
automatically and returns a `.xpi`. We host that file. Mozilla's guide:
<https://extensionworkshop.com/documentation/publish/self-distribution/>

How updates reach users: the manifest's `update_url` points at
`https://amberglow.app/downloads/firefox/updates.json`
(`frontend/src/hosted/public/downloads/firefox/updates.json`). Firefox checks it about
once a day and installs any newer version listed there, after checking the
download against the `update_hash`.

## Fixed manifest values

- **Add-on ID:** `importer@amberglow.app`. Updates are matched by this ID,
  and AMO ties it to our developer account, so never change it.
- **`update_url`:** must keep pointing at the same `updates.json`.
  Installed copies only know the URL they were built with.
- **`strict_min_version`:** `140.0`, the first desktop release that reads
  `data_collection_permissions`.
- **`data_collection_permissions.required`:** `authenticationInfo`,
  `browsingActivity`, `websiteContent`: the same categories as the Chrome
  data usage form above. Firefox shows them at install.
- Desktop only. Firefox for Android does not install self-distributed
  add-ons.

## Release a version

1. Bump `version` in `extension/manifest.json`. A version can be signed
   only once.
2. Build and lint (Docker, no host npm). `--self-hosted` is required, or
   the linter rejects `update_url`, which only listed add-ons must omit:

   ```sh
   python3 extension/tools/pack_firefox.py
   rm -rf /tmp/ff && mkdir /tmp/ff && unzip -q extension/dist/amberglow-importer-firefox-*.zip -d /tmp/ff
   docker run --rm -v /tmp/ff:/ext:ro node:22-slim npx -y web-ext@8 lint --self-hosted --source-dir /ext
   ```

   Expect 0 errors and the `UNSAFE_VAR_ASSIGNMENT` warnings on `popup.js`.
   They are all `innerHTML` set to constant markup (the SVG constants at the
   top of the file, fixed labels). Dynamic values go through `textContent`.
3. Sign it. Either:
   - **By hand:** <https://addons.mozilla.org/developers/> → **Submit a New
     Add-on** (first time) or **Upload New Version** → **On your own** →
     upload the zip. The first upload asks only for the add-on's basic
     details, with no listing, screenshots or privacy policy. Answer **No**
     to the source code question (the code is not minified). When signing
     finishes, download the `.xpi`.
   - **From the CLI:** create API credentials under **Tools → Manage API
     Keys** on AMO, then:

     ```sh
     docker run --rm -v /tmp/ff:/ext -v "$PWD/extension/dist:/out" \
       -e WEB_EXT_API_KEY -e WEB_EXT_API_SECRET node:22-slim \
       npx -y web-ext@8 sign --channel=unlisted --source-dir /ext --artifacts-dir /out
     ```

   Unlisted builds are signed automatically, usually within minutes.
   Mozilla may still review them later and can block a version that breaks
   its policies.
4. Publish it on the site:

   ```sh
   python3 extension/tools/release_firefox.py path/to/signed.xpi
   ```

   This checks that the file is signed and has a new version, then copies it
   to `frontend/src/hosted/public/downloads/firefox/amberglow-importer-<version>.xpi`
   and to `amberglow-importer.xpi` (the stable install link). It also adds
   the version and SHA-256 to `updates.json`.
5. Commit `frontend/src/hosted/public/downloads/firefox/` and deploy the frontend.
   Installed copies update within about a day. To test right away, use
   `about:addons` → gear → **Check for Updates**.

Keep the older `.xpi` files: entries in `updates.json` point at them.

## Install link for users

`https://amberglow.app/downloads/firefox/amberglow-importer.xpi`. Firefox
first asks to let amberglow.app install add-ons, then shows the add-on's
permissions and data collection.

After the first deploy, check the file types:

```sh
curl -sI https://amberglow.app/downloads/firefox/amberglow-importer.xpi | grep -i content-type
# application/x-xpinstall: otherwise Firefox downloads the file instead of installing it
curl -s https://amberglow.app/downloads/firefox/updates.json | head -3
# must be the JSON, not the app's index.html (the SPA fallback)
```

## Other notes

- Backend CORS: when you pin the Chrome origin to its store ID (see
  above), keep the plain `moz-extension://` prefix check in
  `backend/cmd/api/main.go`. Firefox gives each install a random
  `moz-extension://<UUID>` origin, so it cannot be pinned to one ID.
- Check the shortcut: Ctrl+Shift+S is Firefox's own Screenshot shortcut.
  If Firefox's own action wins, users can rebind it in `about:addons` →
  gear → Manage Extension Shortcuts.
