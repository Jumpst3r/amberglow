import crypto from 'crypto'
import fs from 'fs'
import path from 'path'
import zlib from 'zlib'
import type { Plugin } from 'vite'
import lock from './csl-styles.lock.json' with { type: 'json' }

/**
 * Every citation style of the Citation Style Language project, served from
 * the app's own origin.
 *
 * The bundled styles in src/lib/csl/styles are the few most people use; this
 * adds the rest (journal styles, a society's house style), fetched by the
 * browser only when someone picks one. They are served from here rather than
 * from GitHub because the pages' CSP allows `connect-src 'self'` only, and so
 * a writer's choice of journal is not told to a third party.
 *
 * At build time the styles repository is downloaded at the commit pinned in
 * csl-styles.lock.json and checked against the hash recorded there (of the
 * style files themselves, not the archive, whose bytes GitHub does not
 * promise to keep). It is cached under node_modules/.cache, so a rebuild
 * does not download it again. The build then emits, under /csl/<commit>/:
 *
 *   - styles/<name>.txt: each independent style, unmodified (served as
 *     text/plain, which every CDN compresses and no browser renders);
 *   - index.json: every style, independent and dependent, as
 *     [name, title, short title, kind, parent]. A dependent style (a
 *     journal using its publisher's style) is no more than a title and a
 *     parent, so it is listed here instead of being a file of its own.
 *
 * The commit is in the path, so each URL's content never changes and can be
 * cached for good. The dev server serves the same files from the cache.
 * Vitest does neither: tests stub what they need.
 *
 * To update: set `commit` to a newer one, empty `sha256`, build once, and
 * copy the hash the error message reports into the lock file.
 */

export const CSL_STYLES_BASE = `/csl/${lock.commit.slice(0, 12)}/`

/** citation-format → the one-letter kind index.json carries. */
const KIND: Record<string, string> = {
  'author-date': 'a',
  author: 'a',
  numeric: 'n',
  label: 'n',
  note: 'o',
}

type IndexRow = [name: string, title: string, short: string, kind: string, parent: string]

interface Prepared {
  /** Independent styles: name → XML. */
  styles: Map<string, string>
  index: string
}

const cacheDir = path.resolve('node_modules/.cache/csl-styles', lock.commit)

/** The members of a tar archive: path → contents. Regular files only. */
function untar(buf: Buffer): Map<string, Buffer> {
  const out = new Map<string, Buffer>()
  let at = 0
  let longName: string | null = null
  while (at + 512 <= buf.length) {
    const header = buf.subarray(at, at + 512)
    if (header.every((b) => b === 0)) break
    const field = (start: number, len: number) => header.subarray(start, start + len).toString('utf8').replace(/\0.*$/s, '')
    const size = parseInt(field(124, 12).trim() || '0', 8)
    const type = String.fromCharCode(header[156] || 48)
    const prefix = field(345, 155)
    const name = longName ?? (prefix ? `${prefix}/${field(0, 100)}` : field(0, 100))
    longName = null
    const body = buf.subarray(at + 512, at + 512 + size)
    if (type === 'L') longName = body.toString('utf8').replace(/\0.*$/s, '')
    // A pax header (GitHub's archives use them) carries names over 100 bytes.
    else if (type === 'x') longName = /(?:^|\n)\d+ path=([^\n]*)\n/.exec(body.toString('utf8'))?.[1] ?? null
    else if (type === '0' || type === '7') out.set(name, Buffer.from(body))
    at += 512 + Math.ceil(size / 512) * 512
  }
  return out
}

function info(xml: string) {
  const tag = (t: string) => {
    const m = new RegExp(`<${t}>([^<]*)</${t}>`).exec(xml)
    return m ? decodeEntities(m[1].trim()) : ''
  }
  const parent = /<link\s+href="https?:\/\/www\.zotero\.org\/styles\/([a-z0-9-]+)"\s+rel="independent-parent"/.exec(xml)?.[1] ?? ''
  const format = /citation-format="([a-z-]+)"/.exec(xml)?.[1] ?? ''
  return { title: tag('title'), short: tag('title-short'), parent, kind: KIND[format] ?? 'a' }
}

function decodeEntities(s: string): string {
  return s
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&quot;/g, '"')
    .replace(/&apos;/g, "'")
    .replace(/&#(\d+);/g, (_, n: string) => String.fromCodePoint(Number(n)))
    .replace(/&amp;/g, '&')
}

/** sha256 over every style file, in name order: what the lock pins. */
function contentHash(files: [string, Buffer][]): string {
  const h = crypto.createHash('sha256')
  for (const [name, body] of files) {
    h.update(name)
    h.update('\0')
    h.update(body)
    h.update('\0')
  }
  return h.digest('hex')
}

async function download(): Promise<[string, Buffer][]> {
  const url = `https://codeload.github.com/citation-style-language/styles/tar.gz/${lock.commit}`
  const res = await fetch(url)
  if (!res.ok) throw new Error(`CSL styles: ${url} answered ${res.status}`)
  const members = untar(zlib.gunzipSync(Buffer.from(await res.arrayBuffer())))
  const files: [string, Buffer][] = []
  for (const [member, body] of members) {
    // "styles-<commit>/apa.csl" or "styles-<commit>/dependent/nature-chemistry.csl"
    const m = /^[^/]+\/((?:dependent\/)?[a-z0-9-]+\.csl)$/.exec(member)
    if (m) files.push([m[1], body])
  }
  files.sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))
  const got = contentHash(files)
  if (got !== lock.sha256) {
    throw new Error(
      `CSL styles at ${lock.commit} hash to ${got}, but csl-styles.lock.json expects ${lock.sha256 || '(nothing)'}. ` +
        'If you meant to change the pinned commit, put this hash in the lock file.',
    )
  }
  return files
}

async function prepare(): Promise<Prepared> {
  const done = path.join(cacheDir, 'done')
  if (!fs.existsSync(done)) {
    const files = await download()
    fs.rmSync(cacheDir, { recursive: true, force: true })
    fs.mkdirSync(path.join(cacheDir, 'dependent'), { recursive: true })
    for (const [name, body] of files) fs.writeFileSync(path.join(cacheDir, name), body)
    fs.writeFileSync(done, lock.sha256)
  }

  const styles = new Map<string, string>()
  const rows: IndexRow[] = []
  for (const file of fs.readdirSync(cacheDir).filter((f) => f.endsWith('.csl'))) {
    const xml = fs.readFileSync(path.join(cacheDir, file), 'utf8')
    const name = file.slice(0, -4)
    styles.set(name, xml)
    const i = info(xml)
    rows.push([name, i.title, i.short, i.kind, ''])
  }
  for (const file of fs.readdirSync(path.join(cacheDir, 'dependent'))) {
    const i = info(fs.readFileSync(path.join(cacheDir, 'dependent', file), 'utf8'))
    // A dependent style whose parent is missing cannot be rendered.
    if (!styles.has(i.parent)) continue
    rows.push([file.slice(0, -4), i.title, i.short, i.kind, i.parent])
  }
  rows.sort((a, b) => a[1].localeCompare(b[1], 'en'))
  return { styles, index: JSON.stringify(rows) }
}

export default function cslStyles(): Plugin {
  let prepared: Promise<Prepared> | null = null
  const ready = () => (prepared ??= prepare())

  return {
    name: 'csl-styles',
    // Tests never fetch styles; they must not download the repository.
    apply: () => !process.env.VITEST,

    async generateBundle() {
      const { styles, index } = await ready()
      this.emitFile({ type: 'asset', fileName: `${CSL_STYLES_BASE.slice(1)}index.json`, source: index })
      for (const [name, xml] of styles) {
        this.emitFile({ type: 'asset', fileName: `${CSL_STYLES_BASE.slice(1)}styles/${name}.txt`, source: xml })
      }
    },

    configureServer(server) {
      server.middlewares.use(CSL_STYLES_BASE, (req, res, next) => {
        ready().then(({ styles, index }) => {
          const url = (req.url ?? '').split('?')[0]
          if (url === '/index.json') {
            res.setHeader('Content-Type', 'application/json')
            res.end(index)
            return
          }
          const name = /^\/styles\/([a-z0-9-]+)\.txt$/.exec(url)?.[1]
          const xml = name ? styles.get(name) : undefined
          if (!xml) return next()
          res.setHeader('Content-Type', 'text/plain; charset=utf-8')
          res.end(xml)
        }, next)
      })
    },
  }
}
