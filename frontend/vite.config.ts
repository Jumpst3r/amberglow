import { defineConfig, searchForWorkspaceRoot } from 'vite'
import react from '@vitejs/plugin-react'
import path from 'path'
import fs from 'fs'
import thirdPartyLicenses from './vite-plugin-licenses'
import cslStyles, { CSL_STYLES_BASE } from './vite-plugin-csl-styles'

const licenses = thirdPartyLicenses()

/**
 * A deployment's own static files (src/hosted/public/, see src/ext.tsx),
 * served and copied into the build over public/, and extra <head> tags
 * (src/hosted/head.html) added to index.html. The core has neither: without
 * them this does nothing.
 */
const HOSTED_PUBLIC = path.resolve(__dirname, 'src/hosted/public')
const HOSTED_HEAD = path.resolve(__dirname, 'src/hosted/head.html')
const HOSTED_TYPES: Record<string, string> = {
  '.webp': 'image/webp', '.png': 'image/png', '.svg': 'image/svg+xml',
  '.mp4': 'video/mp4', '.webm': 'video/webm',
  '.xpi': 'application/x-xpinstall', '.json': 'application/json',
}
const hostedPublic = {
  name: 'hosted-public',
  transformIndexHtml(html: string, ctx: { filename: string }) {
    if (path.resolve(ctx.filename) !== path.resolve(__dirname, 'index.html') || !fs.existsSync(HOSTED_HEAD)) return html
    return html.replace('</head>', fs.readFileSync(HOSTED_HEAD, 'utf8') + '  </head>')
  },
  configureServer(server: { middlewares: { use: (fn: (req: { url?: string }, res: { setHeader: (k: string, v: string) => void; end: (b: Buffer) => void }, next: () => void) => void) => void } }) {
    if (!fs.existsSync(HOSTED_PUBLIC)) return
    server.middlewares.use((req, res, next) => {
      const rel = decodeURIComponent((req.url ?? '').split('?')[0])
      const file = path.join(HOSTED_PUBLIC, rel)
      if (!file.startsWith(HOSTED_PUBLIC + path.sep) || !fs.existsSync(file) || !fs.statSync(file).isFile()) return next()
      const type = HOSTED_TYPES[path.extname(file).toLowerCase()]
      if (type) res.setHeader('Content-Type', type)
      res.end(fs.readFileSync(file))
    })
  },
  closeBundle() {
    if (!fs.existsSync(HOSTED_PUBLIC)) return
    fs.cpSync(HOSTED_PUBLIC, path.resolve(__dirname, 'dist'), { recursive: true })
  },
}

// The slice of PostCSS's node API the plugin below uses. Typed here rather than
// imported: postcss reaches this project through Vite, not as a dependency.
interface CssNode { type: string; parent?: CssNode; name?: string; params?: string }
interface CssDecl { prop: string }
interface CssRule extends CssNode {
  selector: string
  selectors: string[]
  walkDecls(cb: (d: CssDecl) => void): void
  clone(overrides: { selectors: string[] }): CssRule
  after(node: unknown): void
  remove(): void
}
interface CssAtRule { append(node: unknown): void }
interface CssRoot { walkRules(cb: (r: CssRule) => void): void }

/**
 * Hover styling only where something can hover.
 *
 * A touchscreen applies :hover to whatever was last tapped and leaves it there
 * until something else is touched, so on a phone every tapped button would stay
 * highlighted. The stylesheets carry several hundred :hover rules; rather than
 * fence each by hand, this moves the hover selectors of every *cosmetic* rule
 * into `@media (hover: hover)` at build time, right after where they were, so
 * the cascade is unchanged on a mouse.
 *
 * A rule that reveals something on hover (opacity, visibility, display, size)
 * is left as it was: on a touch device without hover a tap is the only way to
 * reach what it shows, and the phone layer already shows those outright.
 */
const REVEAL_PROPS = /^(opacity|visibility|display|pointer-events|max-height|max-width|width|height|clip-path)$/
const hoverOnlyWhereHoverable = {
  postcssPlugin: 'hover-only-where-hoverable',
  Once(root: CssRoot, { AtRule: AtRuleCtor }: { AtRule: new (init: { name: string; params: string }) => CssAtRule }) {
    root.walkRules((rule) => {
      if (!rule.selector.includes(':hover')) return
      for (let p = rule.parent; p; p = p.parent) {
        if (p.type === 'atrule' && (/keyframes$/i.test(p.name ?? '') || /hover|pointer/.test(p.params ?? ''))) return
      }
      let reveals = false
      rule.walkDecls((d) => { if (REVEAL_PROPS.test(d.prop)) reveals = true })
      if (reveals) return
      const hover = rule.selectors.filter((s) => s.includes(':hover'))
      const rest = rule.selectors.filter((s) => !s.includes(':hover'))
      const media = new AtRuleCtor({ name: 'media', params: '(hover: hover)' })
      media.append(rule.clone({ selectors: hover }))
      rule.after(media)
      if (rest.length) rule.selectors = rest
      else rule.remove()
    })
  },
}

/**
 * Preload the one font file every page paints in.
 *
 * DM Sans is bundled through the app's stylesheet, so the browser only learns
 * it exists once that stylesheet (most of a megabyte) is parsed and text is
 * laid out, so every heading paints in the fallback first and then
 * reflows. A preload in the HTML starts it alongside the stylesheet. Only the
 * Latin upright file: the other subsets are rare enough to wait for.
 */
const preloadBodyFont = {
  name: 'preload-body-font',
  apply: 'build' as const,
  transformIndexHtml: {
    order: 'post' as const,
    handler(html: string, ctx: { bundle?: Record<string, { fileName: string }> }) {
      if (!ctx.bundle || !html.includes('/src/main.tsx') && !html.includes('/assets/main-')) return html
      const font = Object.values(ctx.bundle).find((a) => /dm-sans-latin-opsz-normal-[^/]*\.woff2$/.test(a.fileName))
      if (!font) return html
      return {
        html,
        tags: [{
          tag: 'link',
          attrs: { rel: 'preload', href: `/${font.fileName}`, as: 'font', type: 'font/woff2', crossorigin: '' },
          injectTo: 'head-prepend' as const,
        }],
      }
    },
  },
}

// https://vite.dev/config/
export default defineConfig({
  plugins: [react(), preloadBodyFont, licenses.main, cslStyles(), hostedPublic],
  // Where the CSL styles beyond the bundled ones are served (see the plugin).
  define: {
    __CSL_STYLES_BASE__: JSON.stringify(CSL_STYLES_BASE),
  },
  css: {
    postcss: { plugins: [hoverOnlyWhereHoverable] },
  },
  // The Word add-in's pages are pages of their own, served
  // from the app's origin so they reach the API without CORS. They share the
  // citation engine with the app, and nothing else.
  build: {
    // Vite inlines assets under 4 KB as data: URLs, small font subsets
    // (KaTeX's, JetBrains Mono's) among them. The pages' CSP has font-src
    // 'self' with no data:, so the browser would refuse those and fall back
    // to another font. Fonts stay files; the rest keeps Vite's default.
    assetsInlineLimit: (file) => (/\.(woff2?|ttf|otf|eot)$/i.test(file) ? false : undefined),
    rollupOptions: {
      input: {
        main: path.resolve('index.html'),
        word: path.resolve('addins/word/index.html'),
        'word-connect': path.resolve('addins/word/connect/index.html'),
        'word-commands': path.resolve('addins/word/commands/index.html'),
      },
    },
  },
  resolve: {
    alias: {
      'pdfjs-dist': path.resolve('./node_modules/pdfjs-dist'),
    },
  },
  // The PDF worker is pulled in as `pdfjs-dist/build/pdf.worker.min.mjs?url`.
  // When the dep optimiser pre-bundles pdfjs-dist that `?url` import resolves
  // to a chunk with no default export, and the dev server renders a blank page
  // ("does not provide an export named 'default'"). Production builds go
  // through rollup and are unaffected.
  optimizeDeps: {
    exclude: ['pdfjs-dist'],
  },
  // The citation export worker loads each CSL style as its own chunk, which
  // needs ES-module workers: the default IIFE format cannot code-split.
  worker: {
    format: 'es',
    plugins: () => [licenses.worker()],
  },
  server: {
    // The project root, plus the repository's CHANGELOG.md, which a
    // deployment may render as a page (imported with ?raw).
    fs: {
      allow: [searchForWorkspaceRoot(process.cwd()), path.resolve(__dirname, '../CHANGELOG.md')],
    },
    proxy: {
      '/api': {
        target: 'http://localhost:8080',
        ws: true,
        // Pipe the response by hand so SSE (text/event-stream) chunks reach the
        // browser as soon as the backend flushes them, without buffering.
        selfHandleResponse: true,
        configure: (proxy) => {
          proxy.on('proxyRes', (proxyRes, _req, res) => {
            const headers: Record<string, string | string[]> = {};
            for (const [key, val] of Object.entries(proxyRes.headers)) {
              if (val !== undefined) headers[key] = val;
            }
            res.writeHead(proxyRes.statusCode ?? 200, headers);
            proxyRes.pipe(res);
          });
        },
      },
    },
  },
})
