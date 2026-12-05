import { useEffect, useRef, useState } from "react"
import { DownloadIcon, EllipsisIcon, Trash2Icon } from "lucide-react"
import { toast } from "sonner"
import { Button } from "@/components/ui/button"
import { CopyButton } from "@/components/ui/copy-button"
import { writeClipboard } from "@/lib/clipboard"
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogTitle } from "@/components/ui/dialog"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { Field } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Switch } from "@/components/ui/switch"
import { Textarea } from "@/components/ui/textarea"
import { ApiError, askBrowserAuth, deleteFile, generateKey, keyTooShort, MIN_KEY_LENGTH, pasteText, type UploadResult } from "@/lib/api"
import { expiryDate, expiryWords } from "@/lib/format"
import { demoteHeadings } from "@/lib/html"
import { ToolPage } from "@/components/tool-page"
import { defaultExpiry, type FileInfo, type Site } from "@/lib/state"

// The page of one file: its name and facts, what to do with it, and the file itself when the browser
// can show it (text, markdown, a story, a picture, sound, video, a PDF) or a download when it cannot.
export function FilePage({ site, file }: { site: Site; file: FileInfo }) {
  const [deleted, setDeleted] = useState(false)
  const [deleting, setDeleting] = useState(false)
  // The dialog opens from a menu item that is gone when it closes, so the browser's own focus return
  // lands on the body: the menu's button takes the focus back instead.
  const menuTriggerRef = useRef<HTMLButtonElement | null>(null)
  const inline = file.kind !== "file"
  const title = deleted ? "Deleted" : file.name
  // A path the server gives (the direct address) becomes a full address before it is copied: a path
  // alone is of no use to whoever receives it.
  const address = (path: string) => new URL(path, site.url).href

  return (
    <ToolPage site={site} current="file">
        <header className="file-head">
          <h1 className="file-name">{title}</h1>
          {deleted ? (
            <p className="file-meta">{file.name} is gone. Its link no longer opens anything.</p>
          ) : (
            <>
              <p className="file-meta">
                <span>{file.sizeHuman}</span>
                <span>{file.mimeType}</span>
                {file.expiryUnix ? (
                  <time dateTime={new Date(file.expiryUnix * 1000).toISOString()} title={expiryDate(file.expiryUnix)}>
                    Expires {expiryWords(file.expiryUnix)}
                  </time>
                ) : (
                  <span>Never expires</span>
                )}
              </p>
              <div className="btn-row file-actions">
                <CopyButton value={site.url + file.name} name="Copy link to this file" variant="default" size="default">
                  Copy link
                </CopyButton>
                <Button variant="secondary" asChild>
                  <a href={file.directUrl} download={file.name}>
                    <DownloadIcon aria-hidden="true" />
                    {inline ? "Download" : "Download file"}
                  </a>
                </Button>
                <DropdownMenu>
                  <DropdownMenuTrigger asChild>
                    <Button ref={menuTriggerRef} variant="ghost" size="icon" className="menu-trigger" aria-label="More actions for this file">
                      <EllipsisIcon aria-hidden="true" />
                    </Button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end">
                    <DropdownMenuItem asChild>
                      <a href={file.directUrl} target="_blank" rel="noopener">Open the raw file</a>
                    </DropdownMenuItem>
                    <DropdownMenuItem onClick={() => void copyAndTell(address(file.directUrl), "the direct link")}>Copy direct link</DropdownMenuItem>
                    <DropdownMenuItem onClick={() => void copyAndTell(file.sha256, "the SHA-256 of the file")}>Copy SHA-256</DropdownMenuItem>
                    <DropdownMenuItem asChild>
                      <a href={file.torrentUrl} download={file.name + ".torrent"}>Download torrent</a>
                    </DropdownMenuItem>
                    <DropdownMenuSeparator />
                    <DropdownMenuItem danger onSelect={() => setDeleting(true)}>
                      <Trash2Icon aria-hidden="true" />
                      Delete file
                    </DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
                <DeleteDialog
                  open={deleting}
                  onOpenChange={setDeleting}
                  file={file}
                  site={site}
                  onDeleted={() => { setDeleted(true); toast.success(`Deleted ${file.name}`) }}
                  returnFocusTo={menuTriggerRef}
                />
              </div>
            </>
          )}
        </header>

        {deleted ? null : <Viewer file={file} />}
        {deleted || (file.kind !== "text" && file.kind !== "story") ? null : <CopyForm site={site} file={file} />}
    </ToolPage>
  )
}

type CopyField = "text" | "extension" | "password"
const COPY_FIELD: Record<CopyField, string> = { text: "copy-text", extension: "copy-extension", password: "copy-access-key" }

// The file's text as the start of a new paste: the form the old text and story pages carried, where
// a paste was forked and edited. Closed until asked for (the page is the file). A protected file's
// copy starts protected too: the switch is on and nothing is saved until a password is written or
// the switch is turned off on purpose, so a copy never loses its protection by oversight.
function CopyForm({ site, file }: { site: Site; file: FileInfo }) {
  const [content, setContent] = useState(file.content ?? "")
  const [filename, setFilename] = useState("")
  const [extension, setExtension] = useState(file.extension || "txt")
  const [expiry, setExpiry] = useState(() => defaultExpiry(site)?.seconds ?? 0)
  const [locked, setLocked] = useState(file.protected === true)
  const [accessKey, setAccessKey] = useState("")
  const [apiKey, setApiKey] = useState(() => sessionStorage.getItem("linx-api-key") ?? "")
  const [busy, setBusy] = useState(false)
  // a problem with one field (shown under it) or with the request (shown above the button)
  const [error, setError] = useState<{ field?: CopyField; message: string } | null>(null)
  const [result, setResult] = useState<UploadResult | null>(null)

  const fieldError = (field: CopyField) => (error?.field === field ? error.message : undefined)
  const clear = (field: CopyField) => {
    if (error?.field === field) setError(null)
  }

  const save = async (event: React.FormEvent) => {
    event.preventDefault()
    // the reason goes under the field that was wrong in, which then takes the focus
    const fail = (field: CopyField, message: string) => {
      setError({ field, message })
      document.getElementById(COPY_FIELD[field])?.focus()
    }
    if (!content.trim()) return fail("text", "Write something to save.")
    if (!/^[A-Za-z0-9-]{1,16}$/.test(extension)) return fail("extension", "Enter 1 to 16 letters, numbers, or hyphens, without the dot.")
    if (locked && !accessKey.trim()) return fail("password", "Write a password, or turn the access password off.")
    if (locked && keyTooShort(accessKey)) return fail("password", `Use at least ${MIN_KEY_LENGTH} characters.`)
    setBusy(true)
    try {
      if (site.auth === "basic" && !(await askBrowserAuth(site))) throw new ApiError("This copy needs the instance's key.", "unauthorized", 401)
      const saved = await pasteText(site, content, {
        filename: site.forceRandom ? "" : filename.trim(),
        extension,
        expiry,
        accessKey: locked ? accessKey : undefined,
        apiKey: site.auth === "header" && apiKey ? apiKey : undefined,
      })
      setResult(saved)
      setError(null)
      toast.success(`Saved a copy: ${saved.filename}`, { description: `Expires ${expiryWords(saved.expiry)}.` })
    } catch (err) {
      setError({ message: err instanceof ApiError ? err.message : "The copy was not saved." })
    } finally {
      setBusy(false)
    }
  }

  return (
    <details className="copy">
      <summary>Save a new copy</summary>
      <div className="copy__body">
        <form className="paste__form paste__form--plain" onSubmit={(event) => void save(event)} noValidate>
          <Field label="Text" htmlFor="copy-text" error={fieldError("text")} className="paste__editor-field">
            <Textarea
              id="copy-text"
              className="paste__editor"
              value={content}
              onChange={(event) => {
                setContent(event.target.value)
                clear("text")
              }}
              spellCheck={false}
              aria-invalid={error?.field === "text" ? true : undefined}
            />
          </Field>

          <div className="paste__submit">
            {error && !error.field ? <p className="field__error" role="alert">{error.message}</p> : null}
            <div className="btn-row">
              <Button type="submit" disabled={busy} aria-busy={busy || undefined}>Save a copy</Button>
              {result ? (
                <div className="paste__result">
                  <a className="upload__name" href={result.url}>{result.filename}</a>
                  <CopyButton value={result.url} name={`Copy link to ${result.filename}`} size="sm">Copy link</CopyButton>
                  {result.deleteKey ? (
                    <CopyButton value={result.deleteKey} name={`Copy deletion key for ${result.filename}`} size="sm">Copy deletion key</CopyButton>
                  ) : null}
                </div>
              ) : null}
            </div>
          </div>

          <div className="paste__side">
            <div className="paste__options">
              {!site.forceRandom ? (
                <Field label="Name" htmlFor="copy-name" hint="Leave it empty for a random name.">
                  <Input id="copy-name" value={filename} onChange={(event) => setFilename(event.target.value)} autoComplete="off" spellCheck={false} />
                </Field>
              ) : null}
              <Field label="Type" htmlFor="copy-extension" hint="Without the dot: txt, md, py." error={fieldError("extension")}>
                <Input
                  id="copy-extension"
                  value={extension}
                  onChange={(event) => {
                    setExtension(event.target.value.replace(/^\.+/, ""))
                    clear("extension")
                  }}
                  autoComplete="off"
                  spellCheck={false}
                  aria-invalid={error?.field === "extension" ? true : undefined}
                />
              </Field>
              <Field label="Expires" htmlFor="copy-expiry">
                <select id="copy-expiry" value={expiry} onChange={(event) => setExpiry(Number(event.target.value))}>
                  {site.expiry.map((option) => <option key={option.seconds} value={option.seconds}>{option.label}</option>)}
                </select>
              </Field>
              {site.auth === "header" ? (
                <Field label="API key" htmlFor="copy-api-key">
                  <Input
                    id="copy-api-key"
                    type="password"
                    autoComplete="off"
                    value={apiKey}
                    onChange={(event) => {
                      setApiKey(event.target.value)
                      sessionStorage.setItem("linx-api-key", event.target.value)
                    }}
                  />
                </Field>
              ) : null}
            </div>

            <div className="paste__access">
              {/* one row: the label, the password it opens, the switch; the field is always
                  there (disabled until the switch is on), so the switch cannot move */}
              <div className="field field--row-across">
                <label htmlFor="copy-locked">Access password</label>
                <div className="field__with-action">
                  <Input
                    id="copy-access-key"
                    type="password"
                    autoComplete="off"
                    disabled={!locked}
                    aria-label="Access password"
                    placeholder={`At least ${MIN_KEY_LENGTH} characters`}
                    value={accessKey}
                    onChange={(event) => {
                      setAccessKey(event.target.value)
                      clear("password")
                    }}
                    aria-invalid={error?.field === "password" ? true : undefined}
                  />
                  <Button
                    type="button"
                    variant="secondary"
                    size="sm"
                    disabled={!locked}
                    onClick={() => {
                      setAccessKey(generateKey())
                      clear("password")
                    }}
                  >
                    Generate
                  </Button>
                </div>
                <Switch id="copy-locked" checked={locked} onCheckedChange={(value) => { setLocked(value); setError(null) }} />
              </div>
              {error?.field === "password" ? <p className="field__error" role="alert">{error.message}</p> : null}
              <p className="field__hint">{file.protected
                ? `This file is protected, so the copy is too: write a password of at least ${MIN_KEY_LENGTH} characters, or turn the access password off to make the copy public.`
                : "Limits who can open the copy; it does not encrypt it."}</p>
            </div>
          </div>
        </form>
      </div>
    </details>
  )
}

// The dialog that deletes: it asks for the deletion key first, and the safe answer has the focus.
// It is a sibling of the menu, not an item inside it, so the menu closes and the dialog opens.
function DeleteDialog({
  open,
  onOpenChange,
  file,
  site,
  onDeleted,
  returnFocusTo,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  file: FileInfo
  site: Site
  onDeleted: () => void
  /** the control that opened the menu the dialog was chosen in: it takes the focus back on close */
  returnFocusTo: React.RefObject<HTMLButtonElement | null>
}) {
  const [key, setKey] = useState("")
  const [apiKey, setApiKey] = useState(() => sessionStorage.getItem("linx-api-key") ?? "")
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const keepRef = useRef<HTMLButtonElement | null>(null)
  // The request's own guard: while it is in flight the dialog may be dismissed, and reopening it
  // must not let a second submit start over the first.
  const busyRef = useRef(false)

  // The safe answer has the focus as soon as the dialog is up (React's autoFocus ran when the page
  // mounted, with the dialog still closed).
  useEffect(() => {
    if (open) keepRef.current?.focus()
  }, [open])

  const close = (next: boolean) => {
    if (!next && !busyRef.current) {
      setKey("")
      setError(null)
      setBusy(false)
    }
    onOpenChange(next)
  }

  const remove = async (event: React.FormEvent) => {
    event.preventDefault()
    // one guard for both ways in (the button, and Enter in either field): a second submit while the
    // first is in flight does nothing
    if (busyRef.current || !key.trim()) return
    busyRef.current = true
    setBusy(true)
    setError(null)
    try {
      await deleteFile(site, file.name, key, site.auth === "header" && apiKey ? apiKey : undefined)
      busyRef.current = false
      close(false)
      onDeleted()
    } catch (err) {
      busyRef.current = false
      setError(err instanceof ApiError ? err.message : "The file was not deleted.")
      setBusy(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent
        aria-labelledby="delete-title"
        aria-describedby="delete-description"
        onClose={() => returnFocusTo.current?.focus()}
      >
        <form className="dialog__form" onSubmit={(event) => void remove(event)} noValidate aria-busy={busy || undefined}>
          <DialogTitle id="delete-title">Delete {file.name}?</DialogTitle>
          <DialogDescription id="delete-description">Its link stops working at once. This cannot be undone.</DialogDescription>
          <Field label="Deletion key" htmlFor="delete-key">
            <Input
              id="delete-key"
              type="password"
              autoComplete="off"
              required
              disabled={busy}
              value={key}
              onChange={(event) => setKey(event.target.value)}
            />
          </Field>
          {site.auth === "header" ? (
            <Field label="API key" htmlFor="delete-api-key" hint="Only when the instance takes keys in a header. Kept for this browser tab.">
              <Input
                id="delete-api-key"
                type="password"
                autoComplete="off"
                disabled={busy}
                value={apiKey}
                onChange={(event) => {
                  setApiKey(event.target.value)
                  sessionStorage.setItem("linx-api-key", event.target.value)
                }}
              />
            </Field>
          ) : null}
          {error ? <p className="field__error" role="alert">{error}</p> : null}
          <DialogFooter>
            <DialogClose asChild>
              <Button ref={keepRef} type="button" variant="secondary">Keep the file</Button>
            </DialogClose>
            <Button type="submit" variant="destructive" disabled={!key || busy}>
              <Trash2Icon aria-hidden="true" />
              Delete file
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function Viewer({ file }: { file: FileInfo }) {
  switch (file.kind) {
    case "image":
      return (
        <div className="viewer viewer--media">
          <a href={file.directUrl} download={file.name}><img src={file.directUrl} alt={file.name} width={1920} height={1080} /></a>
        </div>
      )
    case "video":
      return (
        <div className="viewer viewer--media">
          <video src={file.directUrl} controls preload="metadata" playsInline />
        </div>
      )
    case "audio":
      return (
        <div className="viewer viewer--audio">
          <audio src={file.directUrl} controls preload="metadata" />
        </div>
      )
    case "pdf":
      return (
        <div className="viewer viewer--document">
          <iframe src={file.directUrl} title={file.name} />
          {/* said as a condition: Chrome and Edge draw the PDF in the frame, and then this line
              would be telling the visitor their preview is missing while they look at it */}
          <p className="t-small muted">If the preview is unavailable, <a className="link" href={file.directUrl} download={file.name}>download the PDF</a>.</p>
        </div>
      )
    case "text":
      return <TextViewer file={file} />
    case "markdown":
      // the server rendered and sanitized this HTML (bluemonday): the page owns its one h1, so the
      // document's headings step down one level and its ids stay as the server wrote them
      return <article className="prose" dangerouslySetInnerHTML={{ __html: demoteHeadings(file.content ?? "") }} />
    case "story":
      return <StoryViewer file={file} />
    default:
      return (
        <div className="viewer viewer--download">
          <p className="t-lead">The browser cannot show this file inside a page.</p>
          <Button asChild>
            <a href={file.directUrl} download={file.name}>
              <DownloadIcon aria-hidden="true" />
              Download {file.name}
            </a>
          </Button>
          {file.archiveFiles?.length ? (
            <>
              <h2 className="t-h3">Inside the archive</h2>
              <ol className="archive">
                {file.archiveFiles.slice(0, 500).map((entry) => <li key={entry} className="mono">{entry}</li>)}
              </ol>
              {file.archiveFiles.length > 500 ? <p className="t-small muted">{file.archiveFiles.length - 500} more entries are not listed.</p> : null}
            </>
          ) : null}
        </div>
      )
  }
}

function TextViewer({ file }: { file: FileInfo }) {
  const [wrap, setWrap] = useState(true)
  const [highlighted, setHighlighted] = useState<string | null>(null)
  const language = file.language ?? "text"

  // Syntax colours come from highlight.js, loaded only for a file that needs it; its output is
  // escaped HTML, so nothing in the file can become markup
  useEffect(() => {
    let alive = true
    if (language !== "text") {
      import("highlight.js/lib/common").then((mod) => {
        const hljs = mod.default
        if (alive && hljs.getLanguage(language)) setHighlighted(hljs.highlight(file.content ?? "", { language }).value)
      }).catch(() => setHighlighted(null))
    }
    return () => {
      alive = false
    }
  }, [language, file.content])

  return (
    <div className="viewer viewer--text">
      <div className="viewer__bar">
        <label className="viewer__toggle" htmlFor="wrap-lines">
          <Switch id="wrap-lines" checked={wrap} onCheckedChange={setWrap} />
          Wrap lines
        </label>
        <CopyButton value={file.content ?? ""} name="Copy text of the file" size="default">
          Copy text
        </CopyButton>
      </div>
      <pre className={wrap ? "viewer__code is-wrap" : "viewer__code"} tabIndex={0} role="region" aria-label={`Preview of ${file.name}`}>
        {highlighted ? <code dangerouslySetInnerHTML={{ __html: highlighted }} /> : <code>{file.content}</code>}
      </pre>
    </div>
  )
}

// A story: lines starting with ">" are quoted, the rest is the telling. The same bar as a text
// file's, to copy the whole telling
function StoryViewer({ file }: { file: FileInfo }) {
  const lines = file.lines ?? (file.content ?? "").split("\n")
  return (
    <div className="viewer viewer--story">
      <div className="viewer__bar">
        <CopyButton value={file.content ?? ""} name="Copy text of the story" size="default">
          Copy text
        </CopyButton>
      </div>
      <pre className="story" tabIndex={0} role="region" aria-label={`Preview of ${file.name}`}>
        {lines.map((line, i) =>
          line.startsWith(">") ? (
            <span key={i} className="story__quote">{line}{"\n"}</span>
          ) : (
            <span key={i}>{line}{"\n"}</span>
          ),
        )}
      </pre>
    </div>
  )
}

async function copyAndTell(value: string, what: string) {
  const ok = await writeClipboard(value)
  toast(ok ? `Copied ${what}` : `Copy failed: ${what}`)
}
