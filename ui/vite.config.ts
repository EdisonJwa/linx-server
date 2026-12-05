import path from 'node:path'
import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// https://vite.dev/config/
export default defineConfig({
  // The Go server draws every page's shell and names the built files from the
  // manifest (dist/.vite/manifest.json). A relative base keeps the chunks
  // loading each other from wherever the instance is served, under a path
  // prefix (/linx/) as well as at the root.
  base: './',
  plugins: [react(), tailwindcss()],
  // Nothing is inlined as a data: URL: the server's default Content-Security-Policy
  // allows scripts, styles, fonts and images from this origin only (images may also
  // be data: URLs), so an inlined font would be refused and fall back to a system face.
  build: { assetsDir: 'app', manifest: true, assetsInlineLimit: 0 },
  resolve: {
    alias: {
      '@': path.resolve(import.meta.dirname, './src'),
    },
  },
})
