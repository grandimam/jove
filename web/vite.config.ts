import path from "node:path"
import tailwindcss from "@tailwindcss/vite"
import react from "@vitejs/plugin-react"
import { defineConfig } from "vite"

// `npm run dev` serves the UI on :5173 and proxies the API to a local
// `jove server`. `npm run build` writes into the Go package that embeds it.
export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: { alias: { "@": path.resolve(import.meta.dirname, "src") } },
  server: {
    proxy: { "/v1": process.env.JOVE_SERVER ?? "http://127.0.0.1:7070" },
  },
  build: {
    outDir: "../internal/web/dist/app",
    emptyOutDir: true,
    // React, Radix and TanStack together are ~600 kB before gzip (~185 kB
    // after). Markdown is already split out; this isn't worth more chunks yet.
    chunkSizeWarningLimit: 800,
  },
})
