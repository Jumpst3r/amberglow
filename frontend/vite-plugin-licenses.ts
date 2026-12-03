import fs from 'fs'
import path from 'path'
import type { Plugin } from 'vite'

/**
 * The open-source notices for what the build ships.
 *
 * Shipping the bundle to a browser distributes every package in it, and the
 * licenses of nearly all of them (MIT, ISC, BSD, Apache, OFL, CPAL) ask that
 * their copyright notice and license text travel with the code. The minifier
 * drops the comments that carried them, so this collects them instead: every
 * module that ends up in an output chunk (the page's and the workers') is
 * traced to the npm package it came from, and that package's name, version,
 * license and license file are written to `third-party-licenses.json`, which
 * the /licenses page renders, and `third-party-licenses.txt`, the plain copy.
 * Files emitted as assets count too: the fonts, which only the stylesheets
 * reference, and the PDF worker, copied in prebuilt (`pdf.worker.min.mjs?url`).
 *
 * Built from the output rather than package.json, so a dependency that is
 * installed but tree-shaken away is not listed, and one pulled in
 * transitively is.
 */

export interface LicenseEntry {
  name: string
  version: string
  license: string
  homepage?: string
  text?: string
}

// Licenses offered as a choice: the one this project takes, so the page states
// the terms the code is actually used under. Each alternative is permissive or
// weak-copyleft, met here by keeping the notice.
const ELECTED: Record<string, string> = {
  'CPAL-1.0 OR AGPL-1.0': 'CPAL-1.0',
  '(MPL-2.0 OR Apache-2.0)': 'Apache-2.0',
  'EPL-2.0 OR GPL-3.0-or-later': 'EPL-2.0',
}

const LICENSE_FILE = /^(licen[cs]e|copying|notice)(\.(md|txt|markdown))?$/i

function packageRoot(id: string): string | null {
  // Assets' original names are relative to the project root; module ids are absolute.
  const clean = path.resolve(id.replace(/^\0/, '').split('?')[0])
  const at = clean.lastIndexOf('/node_modules/')
  if (at < 0) return null
  const rest = clean.slice(at + '/node_modules/'.length).split('/')
  const depth = rest[0].startsWith('@') ? 2 : 1
  if (rest.length < depth) return null
  return clean.slice(0, at + '/node_modules/'.length) + rest.slice(0, depth).join('/')
}

function readEntry(root: string): LicenseEntry | null {
  let pkg: Record<string, unknown>
  try {
    pkg = JSON.parse(fs.readFileSync(path.join(root, 'package.json'), 'utf8'))
  } catch {
    return null
  }
  const texts = fs.readdirSync(root)
    .filter((f) => LICENSE_FILE.test(f))
    .sort((a, b) => Number(/notice/i.test(a)) - Number(/notice/i.test(b)))
    .map((f) => fs.readFileSync(path.join(root, f), 'utf8').trim())
  // A few packages ship the text but leave package.json without the field.
  const declared = (typeof pkg.license === 'string' ? pkg.license : (pkg.license as { type?: string } | undefined)?.type)
    ?? (/^\W*(the )?mit license/i.test(texts[0] ?? '') ? 'MIT' : 'See license text')
  const repo = typeof pkg.repository === 'string' ? pkg.repository : (pkg.repository as { url?: string } | undefined)?.url
  const homepage = (typeof pkg.homepage === 'string' ? pkg.homepage : undefined)
    ?? repo?.replace(/^git\+/, '').replace(/^git:\/\//, 'https://').replace(/\.git$/, '').replace(/^github:/, 'https://github.com/')
  return {
    name: String(pkg.name),
    version: String(pkg.version),
    license: ELECTED[declared] ?? declared,
    homepage: homepage?.startsWith('http') ? homepage : undefined,
    text: texts.length ? texts.join('\n\n') : declared === 'MIT' ? mitText(authorOf(pkg)) : undefined,
  }
}

/** The package's author as package.json gives it, for a copyright line. */
function authorOf(pkg: Record<string, unknown>): string {
  const a = pkg.author
  if (typeof a === 'string') return a.replace(/\s*<[^>]*>/, '').replace(/\s*\([^)]*\)/, '').trim()
  if (a && typeof a === 'object' && typeof (a as { name?: unknown }).name === 'string') return (a as { name: string }).name
  return `the ${String(pkg.name)} authors`
}

// The MIT license text, for the few MIT packages that ship without a license
// file: the license asks that its notice travel with every copy, and the
// package's own declaration (package.json "license": "MIT", its author) is
// all there is to rebuild it from. Marked as reconstructed.
function mitText(holder: string): string {
  return `(Reconstructed from package.json: the package declares the MIT license but ships no license file.)

MIT License

Copyright (c) ${holder}

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.`
}

interface Output { type: string; moduleIds?: readonly string[]; originalFileNames?: readonly string[] }

/**
 * Returns the plugin for the page build and the one for worker builds. They
 * share what they see: Vite bundles each worker while building the page, so
 * the workers' packages are known by the time the page's bundle is written.
 */
export default function thirdPartyLicenses(): { main: Plugin; worker: () => Plugin } {
  const roots = new Set<string>()
  const collect = (bundle: Record<string, Output>) => {
    for (const out of Object.values(bundle)) {
      const sources = out.type === 'chunk' ? out.moduleIds : out.originalFileNames
      for (const id of sources ?? []) {
        const root = packageRoot(id)
        if (root) roots.add(root)
      }
    }
  }
  const worker = (): Plugin => ({
    name: 'third-party-licenses:worker',
    generateBundle(_, bundle) { collect(bundle) },
  })
  const main: Plugin = {
    name: 'third-party-licenses',
    apply: 'build',
    generateBundle(_, bundle) {
      collect(bundle)
      const byName = new Map<string, LicenseEntry>()
      for (const root of roots) {
        const entry = readEntry(root)
        if (entry) byName.set(`${entry.name}@${entry.version}`, entry)
      }
      const entries = [...byName.values()].sort((a, b) => a.name.localeCompare(b.name) || a.version.localeCompare(b.version))
      this.emitFile({ type: 'asset', fileName: 'third-party-licenses.json', source: JSON.stringify(entries) })
      this.emitFile({
        type: 'asset',
        fileName: 'third-party-licenses.txt',
        source: entries.map((e) =>
          [e.name,`License: ${e.license}`, e.homepage ?? '', '', e.text ?? '(no license file in the package)']
            .filter((l, i) => i !== 2 || l).join('\n'),
        ).join(`\n\n${'-'.repeat(72)}\n\n`) + '\n',
      })
    },
  }
  return { main, worker }
}
