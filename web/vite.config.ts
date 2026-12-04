import path from "node:path"
import tailwindcss from "@tailwindcss/vite"
import react from "@vitejs/plugin-react"
import { defineConfig } from "vite"

// `npm run dev` serves the UI on :5173 and proxies the API to a local
// `jove server`. `npm run build` writes into the Go package that embeds it.
export default defineConfig(({ mode }) => ({
  root: mode === "site" ? path.resolve(import.meta.dirname, "site") : import.meta.dirname,
  // The public site is served at https://tools.grandimam.net/jove/, so its
  // URLs carry that prefix (deploy/Caddyfile.site). Vite adds it to what it
  // bundles and to root-absolute paths in site/index.html, like /favicon.svg.
  base: mode === "site" ? "/jove/" : "/",
  publicDir: path.resolve(import.meta.dirname, "public"),
  plugins: [react(), tailwindcss()],
  resolve: { alias: { "@": path.resolve(import.meta.dirname, "src"), "/src": path.resolve(import.meta.dirname, "src") } },
  server: {
    proxy: { "/v1": process.env.JOVE_SERVER ?? "http://127.0.0.1:7070" },
  },
  build: {
    outDir: mode === "site" ? path.resolve(import.meta.dirname, "../dist/site") : "../internal/web/dist/app",
    emptyOutDir: true,
    // React, Radix and TanStack together are ~600 kB before gzip (~185 kB
    // after). Markdown is already split out; this isn't worth more chunks yet.
    chunkSizeWarningLimit: 800,
    // Vite inlines small assets as data: URLs, but jove's CSP only loads
    // fonts from 'self' (internal/web/web.go), so fonts stay files.
    assetsInlineLimit: (file) => (/\.(woff2?|ttf|otf)$/.test(file) ? false : undefined),
  },
}))
