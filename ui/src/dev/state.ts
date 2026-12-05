import type { AppState } from "@/lib/state"

// The page state while the app runs on its own (the design lab, `vite dev`): what the server would
// render for an instance with the common settings. The page is chosen with ?page=home|paste|file|
// code|md|api|access|error|custom, or by VITE_PAGE at build time; ?auth=header|basic asks for an
// instance that takes keys (?page=api&auth=header), and ?path=/linx/ for one under a prefix.
export function devState(): AppState {
  const query = typeof location === "undefined" ? null : new URLSearchParams(location.search)
  const fromQuery = query?.get("page")
  const auth = query?.get("auth")
  const prefix = query?.get("path") ?? "/"
  const path = prefix.endsWith("/") ? prefix : prefix + "/"
  return {
    site: {
      name: "linx",
      path,
      selifPath: "selif/",
      url: `http://localhost:5173${path}`,
      auth: auth === "header" || auth === "basic" ? auth : "none",
      forceRandom: query?.get("random") === "1",
      maxSize: 4 * 1000 * 1000 * 1000,
      remoteUploads: false,
      expiry: [
        { seconds: 300, label: "5 minutes" },
        { seconds: 60 * 60, label: "1 hour" },
        { seconds: 24 * 60 * 60, label: "1 day" },
        { seconds: 7 * 24 * 60 * 60, label: "1 week" },
        { seconds: 30 * 24 * 60 * 60, label: "1 month" },
      ],
      nav: [
        { href: path, label: "Upload" },
        { href: path + "paste/", label: "Paste" },
        { href: path + "API/", label: "API" },
        { href: path + "about/", label: "About" },
      ],
    },
    page: pageFromName(fromQuery ?? String(import.meta.env.VITE_PAGE ?? "home")),
  }
}

function pageFromName(name: string): AppState["page"] {
  switch (name) {
    case "paste":
      return { kind: "paste" }
    case "file":
      return {
        kind: "file",
        file: {
          name: "notes.txt",
          size: 1536,
          sizeHuman: "1.5 KB",
          mimeType: "text/plain",
          expiryUnix: Math.floor(Date.now() / 1000) + 3600,
          expiryHuman: "1 hour",
          sha256: "0".repeat(64),
          kind: "text",
          directUrl: "/selif/notes.txt",
          torrentUrl: "/notes.txt/torrent",
          archiveFiles: null,
          content: "A line of text.\nAnother line.\n",
          language: "text",
        },
      }
    case "error":
      return { kind: "error", status: 404, title: "Not found", message: "There is no file with that name." }
    case "error401":
      return { kind: "error", status: 401, title: "Unauthorized", message: "" }
    case "error500":
      return { kind: "error", status: 500, title: "Something went wrong", message: "" }
    case "access":
      return { kind: "access", name: "report.pdf", unlockPath: "/report", error: "That password does not open this file." }
    case "api":
      return { kind: "api" }
    case "custom":
      return {
        kind: "custom",
        name: "About",
        html: "<h1>About this instance</h1><p>It runs <strong>linx</strong>. Ask the operator for a key.</p><ul><li>Files</li><li>Pastes</li></ul>",
      }
    case "md":
      return {
        kind: "file",
        file: {
          name: "README.md",
          size: 532,
          sizeHuman: "532 B",
          mimeType: "text/markdown",
          expiryUnix: 0,
          expiryHuman: "",
          sha256: "0".repeat(64),
          kind: "markdown",
          directUrl: "/selif/README.md",
          torrentUrl: "/README.md/torrent",
          archiveFiles: null,
          content: "<h1>Notes</h1><p>A paragraph with <code>code</code> and a <a href=\"#\">link</a>.</p><h2>Lists</h2><ul><li>one</li><li>two</li></ul><pre><code>go build ./...</code></pre>",
        },
      }
    case "code":
      return {
        kind: "file",
        file: {
          name: "main.go",
          size: 512,
          sizeHuman: "512 B",
          mimeType: "text/x-go",
          expiryUnix: Math.floor(Date.now() / 1000) + 86400,
          expiryHuman: "1 day",
          sha256: "0".repeat(64),
          kind: "text",
          directUrl: "/selif/main.go",
          torrentUrl: "/main.go/torrent",
          archiveFiles: null,
          content: 'package main\n\nimport "fmt"\n\n// the entry point\nfunc main() {\n\tfmt.Println("hello")\n}\n',
          language: "go",
        },
      }
    default:
      return { kind: "home" }
  }
}
