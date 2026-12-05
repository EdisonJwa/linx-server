# ui — the web interface

The interface of linx-server: React, TypeScript and Vite, built into `dist/`
and embedded in the Go binary (`//go:embed all:ui/dist` in `main.go`).

## How a page is served

One page per address; there is no client-side router.

1. The Go server draws the HTML shell for every page (`internal/web/shell.go`): the kit's
   stylesheets and scripts, the mount point (`#root`), the page's content for
   a visitor without JavaScript (inside `<noscript>`), the page's state as
   JSON in `<script type="application/json" id="linx-state">`, and the entry
   module from `dist/.vite/manifest.json`.
2. The app reads the state (`src/lib/state.ts`) and mounts the page it names.

`src/lib/state.ts` is the contract with the server. `internal/web/state.go` mirrors it
field for field: change both together. `src/dev/state.ts` holds the sample
state the app runs on by itself (`vite dev`, the design lab); a production
build never includes it.

## Layout

- `index.html` — the same shell for `vite dev` and `vite preview`; the
  server's shell is `internal/web/shell.go`.
- `src/main.tsx`, `src/App.tsx` — entry: read the state, mount the page,
  then load the kit's scripts (`src/kit.ts`) under the instance's path prefix.
- `src/pages/` — `home` (the upload window itself: the front page is the
  application, not a landing page), `paste`, `file` (the viewers, and the form
  that saves a text or story file as a new paste), `api` (the API page and
  custom pages), `status` (the password prompt and error pages).
- `src/components/upload-widget.tsx` — the upload window: drop, paste, choose
  or fetch a file; expiry, random name, password; progress; the result; delete.
- `src/components/site-nav.tsx`, `tool-page.tsx` — the header (with the phone
  sheet's focus handling), and the frame and foot of every page that is not
  the first.
- `src/components/ui/` — the shadcn/ui primitives (`components.json`) on the
  design tokens: button, copy button, dialog, menu, field, input, switch,
  progress, textarea, toaster.
- `src/lib/` — `api.ts` (the server's API from the browser), `detect.ts`
  (reads a paste's type from its text), `html.ts`, `format.ts`, `announce.ts`.
- `src/styles/components.css` — all of the app's own CSS, on the kit's tokens.
- `public/assets/**` — the design kit, served verbatim. **Never edit these
  files**: the gate compares them byte for byte with the kit's copy.
- `public/favicon.svg`, `public/share.jpg` — the icon and the link-preview
  picture (1200×630, a still of the upload window).
- `dist/` — the production build. It is committed, because the binary embeds
  it and `go build` must work without Node.

## Commands

```sh
npm ci
npm run dev        # the app on its sample state, with hot reload
npm run build      # type-check (tsc -b) and build dist/
npm run preview    # serve dist/ on http://localhost:4173
npm test           # node --test on src/lib/*.test.ts
npm run lint       # oxlint on src/
```

After any change under `src/` or `public/`, run `npm run build` and commit
`dist/` with it: a stale `dist/` is what a `go build` ships. Never commit a
build made with `VITE_LAB=1` (it carries the sample state) — CI checks for
the manifest's entry module and runs the tests against a fresh build.

Nothing is inlined as a `data:` URL (`assetsInlineLimit: 0`): the server's
default Content-Security-Policy allows fonts from this origin only.

## Design gate

The design kit ships a checker. Run it from this folder against a running
server that serves this build (the real server, or `npm run preview` on a
lab build):

```sh
node <design-taste-frontend skill>/scripts/gate.mjs --start http://127.0.0.1:8080/ \
  --kind software --category "file sharing" --primary "Upload a file"
node <design-taste-frontend skill>/scripts/gate.mjs http://127.0.0.1:8080/
```

It FAILs while a fixable problem remains (a section that is not a whole number
of screens, a control without a name, a clipped text at 390 px, an edited kit
file) and passes with WARNs otherwise. Its state lives in `.taste-skill/`,
which is not committed.
