import { useEffect, useRef, useState } from "react"
import { DownloadIcon, EllipsisIcon, LinkIcon, Loader2Icon, Trash2Icon } from "lucide-react"
import { toast } from "sonner"
import { Button } from "@/components/ui/button"
import { CopyButton } from "@/components/ui/copy-button"
import { writeClipboard } from "@/lib/clipboard"
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogTitle } from "@/components/ui/dialog"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { Field } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Progress } from "@/components/ui/progress"
import { Switch } from "@/components/ui/switch"
import { ApiError, askBrowserAuth, deleteFile, generateKey, keyTooShort, MIN_KEY_LENGTH, uploadFile, uploadRemote, type UploadOptions, type UploadResult } from "@/lib/api"
import { announce } from "@/lib/announce"
import { bytes, expiryWords } from "@/lib/format"
import { defaultExpiry, type Site } from "@/lib/state"
import { UploadQueue } from "@/lib/upload-queue"

// The upload window: the page's product and the hero's picture. Files come in by drop, paste, the
// file picker or a URL; each one gets a row with its link, and the card at the window's foot holds
// the latest result.

type ItemState = "queued" | "uploading" | "done" | "error" | "canceled" | "deleted"
type Item = {
  id: number
  name: string
  size: number
  state: ItemState
  progress: number
  result: UploadResult | null
  error: string | null
  controller: AbortController | null
}

const API_KEY = "linx-api-key"
const MAX_AT_ONCE = 3

export function UploadWidget({ site }: { site: Site }) {
  const windowRef = useRef<HTMLDivElement | null>(null)
  const inputRef = useRef<HTMLInputElement | null>(null)
  const nextId = useRef(1)
  const [items, setItems] = useState<Item[]>([])
  const [over, setOver] = useState(false)
  const [expiry, setExpiry] = useState(() => defaultExpiry(site)?.seconds ?? 0)
  const [randomize, setRandomize] = useState(true)
  const [locked, setLocked] = useState(false)
  const [accessKey, setAccessKey] = useState("")
  const [passwordError, setPasswordError] = useState<string | null>(null)
  const [apiKey, setApiKey] = useState(() => sessionStorage.getItem(API_KEY) ?? "")
  const [remoteUrl, setRemoteUrl] = useState("")
  const [fetching, setFetching] = useState(false)
  const [pendingDelete, setPendingDelete] = useState<Item | null>(null)
  const [deleting, setDeleting] = useState(false)
  // the click guard, so a second press lands before React has rendered the disabled button
  const deletingRef = useRef(false)
  // file uploads run through the queue (three at a time); each keeps the options it was given
  const [queue] = useState(() => new UploadQueue<UploadOptions>(MAX_AT_ONCE))

  const update = (id: number, patch: Partial<Item>) => setItems((list) => list.map((item) => (item.id === id ? { ...item, ...patch } : item)))
  const active = items.filter((item) => item.state === "uploading").length
  // The latest result is the newest upload that finished or failed (the list is newest first, and a
  // deleted one no longer counts): the card must never hold the previous file's link.
  const latest = items.find((item) => item.state === "done" || item.state === "error")
  const busy = items.some((item) => item.state === "uploading" || item.state === "queued")

  const options = (): UploadOptions => ({
    expiry,
    randomize: randomize && !site.forceRandom,
    accessKey: locked && accessKey ? accessKey : undefined,
    apiKey: site.auth === "header" && apiKey ? apiKey : undefined,
  })

  // With the access password switched on, nothing goes out until the password is written: an upload
  // that slipped through without it would be public, and the visitor chose otherwise.
  const passwordReady = () => {
    if (!locked) return true
    if (!accessKey.trim()) {
      setPasswordError("Enter a password, or turn the access password off.")
    } else if (keyTooShort(accessKey)) {
      setPasswordError(`Use at least ${MIN_KEY_LENGTH} characters.`)
    } else {
      return true
    }
    document.getElementById("access-key")?.focus()
    return false
  }

  async function runUpload(item: Item, file: File, opts: UploadOptions, signal: AbortSignal) {
    update(item.id, { state: "uploading", progress: 0 })
    try {
      if (site.auth === "basic" && !(await askBrowserAuth(site, signal))) {
        throw new ApiError("This upload needs the instance's key.", "unauthorized", 401)
      }
      const result = await uploadFile(site, file, opts, (p) => update(item.id, { progress: p.fraction }), signal)
      update(item.id, { state: "done", result, progress: 1 })
      const copied = await writeClipboard(result.url)
      toast.success(copied ? `Copied the link to ${result.filename}` : `${result.filename} is online`, {
        description: `Expires ${expiryWords(result.expiry)}.`,
      })
    } catch (err) {
      const canceled = err instanceof ApiError && err.code === "aborted"
      update(item.id, { state: canceled ? "canceled" : "error", error: canceled ? null : messageOf(err) })
      if (!canceled) {
        // said out loud too: the row's own words can be below the fold of a short window
        const message = messageOf(err)
        toast.error(`${item.name} was not uploaded`, { description: message })
        announce(`${item.name} was not uploaded. ${message}`)
      }
    }
  }

  // A file picked from the page's closing button lands here, far above where the visitor stands:
  // the window comes into view when it is not already.
  const reveal = () => {
    const el = windowRef.current
    if (!el) return
    const box = el.getBoundingClientRect()
    if (box.top >= 0 && box.bottom <= window.innerHeight) return
    const still = window.matchMedia("(prefers-reduced-motion: reduce)").matches
    el.scrollIntoView({ block: "center", behavior: still ? "auto" : "smooth" })
  }

  function addFiles(files: File[]) {
    if (!files.length || !passwordReady()) return
    for (const file of files) {
      const item: Item = { id: nextId.current++, name: file.name, size: file.size, state: "queued", progress: 0, result: null, error: null, controller: null }
      setItems((list) => [item, ...list])
      // The queue holds this file's own copy of the form's choices: editing the form while it waits
      // does not change what the file is uploaded with.
      queue.add({
        id: item.id,
        options: { ...options() },
        start: (opts, signal) => runUpload(item, file, opts, signal),
      })
    }
    reveal()
  }

  // A waiting file leaves the line; a running one is aborted through its own signal, and the
  // request's catch marks it canceled (including while the browser's key prompt is up).
  function cancel(item: Item) {
    if (item.controller) {
      item.controller.abort()
      return
    }
    if (queue.cancel(item.id) === "queued") update(item.id, { state: "canceled" })
  }

  // Listeners added once call the addFiles of the latest render, which alone knows the options.
  const addFilesRef = useRef(addFiles)
  useEffect(() => {
    addFilesRef.current = addFiles
  })

  // A new upload joins the top of the list: the list goes back to its top with it, so the row is
  // in view even after the visitor has scrolled down among the older ones.
  const listRef = useRef<HTMLUListElement | null>(null)
  const count = items.length
  useEffect(() => {
    listRef.current?.scrollTo({ top: 0 })
  }, [count])

  // A file dropped anywhere on the page, or pasted anywhere that is not a text field, uploads like
  // one dropped on the window: the page's own words promise as much.
  useEffect(() => {
    const carriesFiles = (event: DragEvent) => Array.from(event.dataTransfer?.types ?? []).includes("Files")
    const onDragOver = (event: DragEvent) => {
      if (!carriesFiles(event)) return
      // without this the browser opens the file itself when it is dropped
      event.preventDefault()
      setOver(true)
    }
    const onDragLeave = (event: DragEvent) => {
      if (!event.relatedTarget) setOver(false)
    }
    const onDrop = (event: DragEvent) => {
      if (!carriesFiles(event)) return
      event.preventDefault()
      setOver(false)
      addFilesRef.current(Array.from(event.dataTransfer?.files ?? []))
    }
    const onPaste = (event: ClipboardEvent) => {
      const target = event.target as HTMLElement | null
      if (target?.closest("input, textarea, select, [contenteditable]")) return
      const files = Array.from(event.clipboardData?.files ?? [])
      if (files.length) {
        event.preventDefault()
        addFilesRef.current(files)
      }
    }
    document.addEventListener("dragover", onDragOver)
    document.addEventListener("dragleave", onDragLeave)
    document.addEventListener("drop", onDrop)
    document.addEventListener("paste", onPaste)
    return () => {
      document.removeEventListener("dragover", onDragOver)
      document.removeEventListener("dragleave", onDragLeave)
      document.removeEventListener("drop", onDrop)
      document.removeEventListener("paste", onPaste)
    }
  }, [])

  async function fetchRemote() {
    const url = remoteUrl.trim()
    if (!url || !passwordReady()) return
    const controller = new AbortController()
    const opts = { ...options() }
    const item: Item = { id: nextId.current++, name: url, size: 0, state: "uploading", progress: 0, result: null, error: null, controller }
    setItems((list) => [item, ...list])
    setFetching(true)
    try {
      if (site.auth === "basic" && !(await askBrowserAuth(site, controller.signal))) {
        throw new ApiError("This fetch needs the instance's key.", "unauthorized", 401)
      }
      const result = await uploadRemote(site, url, opts, controller.signal)
      update(item.id, { state: "done", result, progress: 1, controller: null })
      setRemoteUrl("")
      toast.success(`Fetched ${result.filename}`, { description: `Expires ${expiryWords(result.expiry)}.` })
    } catch (err) {
      const canceled = err instanceof ApiError && err.code === "aborted"
      const message = messageOf(err)
      update(item.id, { state: canceled ? "canceled" : "error", error: canceled ? null : message, controller: null })
      if (!canceled) toast.error("The file was not fetched", { description: message })
    } finally {
      setFetching(false)
    }
  }

  async function remove(item: Item) {
    if (!item.result || deletingRef.current) return
    deletingRef.current = true
    setDeleting(true)
    try {
      await deleteFile(site, item.result.filename, item.result.deleteKey, options().apiKey)
      update(item.id, { state: "deleted" })
      toast.success(`Deleted ${item.result.filename}`)
    } catch (err) {
      toast.error(`The file was not deleted`, { description: messageOf(err) })
    } finally {
      deletingRef.current = false
      setDeleting(false)
      // a confirmation that was dismissed meanwhile stays dismissed; a newer one is left alone
      setPendingDelete((current) => (current?.id === item.id ? null : current))
    }
  }

  const slim = items.length > 0
  const live = items.some((item) => item.state === "uploading" || item.state === "queued")

  // data-ui marks the window as the product's own screen (the kit's marker for a UI fragment): the
  // hero's picture, whose words and buttons belong to the product and not to the page's copy.
  return (
    <div className="window" ref={windowRef} data-ui="" data-over={over || undefined}>
      <div className="window__bar">
        <span className="ui-dots" aria-hidden="true"><i></i><i></i><i></i></span>
        <span className="window__title">{site.name} / Upload</span>
        <span className="ui-spacer" />
        <span>Up to {bytes(site.maxSize)} a file</span>
      </div>

      <div className="window__body">
        <div
          className={slim ? "dropzone dropzone--slim" : "dropzone dropzone--fill"}
          data-over={over || undefined}
          onClick={() => inputRef.current?.click()}
        >
          <input
            ref={inputRef}
            id="file"
            type="file"
            multiple
            hidden
            onChange={(event) => {
              addFiles(Array.from(event.target.files ?? []))
              event.target.value = ""
            }}
          />
          {slim ? (
            <span className="dropzone__hint">Drop another file</span>
          ) : (
            <>
              <UploadGlyph />
              <span className="dropzone__title">Drop a file here</span>
              <span className="dropzone__hint">or paste one from the clipboard</span>
            </>
          )}
          <Button type="button" onClick={(event) => { event.stopPropagation(); inputRef.current?.click() }}>
            Choose a file
          </Button>
        </div>

        <div className="upload-options">
          {/* Two short choices, one pair: each label sits above its control and the two controls share
              a line. They are not cells of a stretching grid, which left a void to their right and, when
              the cell was narrow, put the switch's label on a different line from the switch. */}
          <div className="upload-options__choices">
            <Field label="Expires" htmlFor="expiry">
              <select id="expiry" value={expiry} onChange={(event) => setExpiry(Number(event.target.value))}>
                {site.expiry.map((option) => (
                  <option key={option.seconds} value={option.seconds}>{option.label}</option>
                ))}
              </select>
            </Field>
            <Field label="Random filename" htmlFor="randomize">
              <Switch id="randomize" checked={randomize || site.forceRandom} disabled={site.forceRandom} onCheckedChange={setRandomize} />
            </Field>
          </div>
          {/* One row: the label, the password it opens, the switch. The row is the control height
              and the field is always there (disabled until the switch is on), so turning the
              switch on never moves the switch. */}
          <div className="field field--row-across upload-options__wide">
            <label htmlFor="locked">Access password</label>
            <div className="field__with-action">
              <Input
                id="access-key"
                type="password"
                autoComplete="off"
                disabled={!locked}
                aria-label="Access password"
                placeholder={`At least ${MIN_KEY_LENGTH} characters`}
                value={accessKey}
                onChange={(event) => {
                  setAccessKey(event.target.value)
                  if (passwordError) setPasswordError(null)
                }}
                aria-invalid={passwordError ? true : undefined}
              />
              <Button
                type="button"
                variant="secondary"
                size="sm"
                disabled={!locked}
                onClick={() => { setAccessKey(generateKey()); setPasswordError(null) }}
              >
                Generate
              </Button>
            </div>
            <Switch id="locked" checked={locked} onCheckedChange={(value) => { setLocked(value); setPasswordError(null) }} />
          </div>
          {passwordError ? <p className="field__error" role="alert">{passwordError}</p> : null}
          {site.auth === "header" ? (
            <Field label="API key" htmlFor="api-key" hint="This instance takes uploads only with a key." className="upload-options__wide">
              <Input
                id="api-key"
                type="password"
                autoComplete="off"
                value={apiKey}
                onChange={(event) => {
                  setApiKey(event.target.value)
                  sessionStorage.setItem(API_KEY, event.target.value)
                }}
              />
            </Field>
          ) : null}
          {site.remoteUploads ? (
            <Field label="Fetch from a URL" htmlFor="remote-url" className="upload-options__wide">
              <div className="upload-options__fetch">
                <Input
                  id="remote-url"
                  type="url"
                  inputMode="url"
                  placeholder="https://example.com/file.zip"
                  value={remoteUrl}
                  onChange={(event) => setRemoteUrl(event.target.value)}
                  onKeyDown={(event) => {
                    if (event.key === "Enter") {
                      event.preventDefault()
                      void fetchRemote()
                    }
                  }}
                />
                <Button type="button" variant="secondary" onClick={() => void fetchRemote()} disabled={fetching || !remoteUrl.trim()} aria-busy={fetching || undefined}>
                  {fetching ? <Loader2Icon className="animate-spin" aria-hidden="true" /> : <LinkIcon aria-hidden="true" />}
                  Fetch
                </Button>
              </div>
            </Field>
          ) : null}
        </div>

        <ul className="uploads" aria-label="Your uploads" ref={listRef}>
          {items.map((item) => (
            <UploadRow key={item.id} item={item} site={site} onCancel={() => cancel(item)} onDelete={() => setPendingDelete(item)} />
          ))}
          {busy ? <li className="sr-only" role="status">{active ? `${active} upload${active === 1 ? "" : "s"} in progress` : "Uploads waiting"}</li> : null}
        </ul>
      </div>

      {/* The result card is the window's own foot, under the part that scrolls (the target, the
          options, the list): it keeps the kit float's look (assets/layout/layout.css .ly-float) but is
          never laid over a control, and it stays in view whatever the window's height and however long
          the list grows (components.css .upload-float). */}
      <div className="ly-float upload-float" data-quiet={items.length === 0 || undefined}>
        <div className="ly-float__row">
          {/* the pulsing "live" mark runs only while something is being uploaded: at rest the card is a still picture */}
          <span className={live ? "ly-live" : undefined}>{floatTitle(items, latest)}</span>
          <span>{latest?.result ? bytes(latest.result.size) : `Up to ${bytes(site.maxSize)}`}</span>
        </div>
        <div className="ly-float__title">{floatText(latest)}</div>
        {latest?.result ? (
          <CopyButton value={latest.result.url} name={`Copy link to ${latest.result.filename}`} variant="secondary" size="sm" className="upload-float__copy">
            Copy link
          </CopyButton>
        ) : null}
      </div>

      <Dialog open={pendingDelete !== null} onOpenChange={(open) => { if (!open) setPendingDelete(null) }}>
        <DialogContent aria-labelledby="delete-title" aria-describedby="delete-description">
          <DialogTitle id="delete-title">Delete {pendingDelete?.result?.filename}?</DialogTitle>
          <DialogDescription id="delete-description">Its link stops working at once. This cannot be undone.</DialogDescription>
          <DialogFooter>
            <DialogClose asChild>
              <Button variant="secondary" autoFocus disabled={deleting}>Keep the file</Button>
            </DialogClose>
            <Button variant="destructive" disabled={deleting} aria-busy={deleting || undefined} onClick={() => pendingDelete && void remove(pendingDelete)}>
              <Trash2Icon aria-hidden="true" />
              Delete file
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}

function UploadRow({ item, site, onCancel, onDelete }: { item: Item; site: Site; onCancel: () => void; onDelete: () => void }) {
  const result = item.result
  return (
    <li className="upload" data-state={item.state}>
      <div className="upload__text">
        {result ? (
          <a className="upload__name" href={result.url}>{result.filename}</a>
        ) : (
          <span className="upload__name">{item.name}</span>
        )}
        <div className="upload__meta">
          {item.size ? <span>{bytes(item.size)}</span> : null}
          {result ? (
            <>
              <time dateTime={result.expiry ? new Date(result.expiry * 1000).toISOString() : undefined}>
                {result.expiry ? `Expires ${expiryWords(result.expiry)}` : "Never expires"}
              </time>
              {result.accessKey ? <span>Password-protected</span> : null}
            </>
          ) : null}
        </div>
      </div>
      <div className="upload__actions">
        {item.state === "uploading" || item.state === "queued" ? (
          <Button type="button" variant="ghost" size="sm" onClick={onCancel}>Cancel</Button>
        ) : null}
        {item.state === "queued" ? <span className="upload__meta">Waiting</span> : null}
        {item.state === "canceled" ? <span className="upload__meta">Canceled</span> : null}
        {item.state === "deleted" ? <span className="upload__meta">Deleted</span> : null}
        {item.state === "done" && result ? (
          <>
            <CopyButton value={result.url} name={`Copy link to ${result.filename}`} />
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button type="button" variant="ghost" size="icon-sm" aria-label={`More actions for ${result.filename}`}>
                  <EllipsisIcon aria-hidden="true" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                <DropdownMenuItem asChild>
                  <a href={result.directUrl} download={result.filename}><DownloadIcon aria-hidden="true" />Download file</a>
                </DropdownMenuItem>
                <DropdownMenuItem onClick={() => copyAndTell(result.directUrl, `the direct link to ${result.filename}`)}>Copy direct link</DropdownMenuItem>
                <DropdownMenuItem onClick={() => copyAndTell(result.deleteKey, `the deletion key for ${result.filename}`)}>Copy deletion key</DropdownMenuItem>
                <DropdownMenuItem onClick={() => copyAndTell(result.sha256sum, `the SHA-256 of ${result.filename}`)}>Copy SHA-256</DropdownMenuItem>
                <DropdownMenuItem asChild>
                  <a href={site.path + encodeURIComponent(result.filename) + "/torrent"}>Download torrent</a>
                </DropdownMenuItem>
                <DropdownMenuSeparator />
                <DropdownMenuItem danger onSelect={onDelete}>
                  <Trash2Icon aria-hidden="true" />
                  Delete file
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </>
        ) : null}
      </div>
      {item.state === "uploading" ? (
        <Progress className="upload__bar" value={item.progress * 100} label={`Uploading ${item.name}`} />
      ) : null}
      {item.state === "error" && item.error ? <p className="upload__error">{item.error}</p> : null}
    </li>
  )
}

// A plain arrow into a tray, drawn with the kit's stroke (assets/ui/base.css .ui-icon)
function UploadGlyph() {
  return (
    <svg className="upload-glyph" viewBox="0 0 32 32" aria-hidden="true">
      <path d="M16 19V5m0 0-6 6m6-6 6 6" />
      <path d="M6 20v5a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-5" />
    </svg>
  )
}

function messageOf(err: unknown) {
  return err instanceof Error ? err.message : "The upload failed."
}

function floatTitle(items: Item[], latest: Item | undefined) {
  if (items.some((item) => item.state === "uploading")) return "Uploading"
  if (latest?.state === "error") return "Not uploaded"
  if (latest?.result) return "Link ready"
  return "Ready"
}

function floatText(latest: Item | undefined) {
  if (latest?.state === "error") return latest.error ?? "The upload failed."
  if (latest?.result) return latest.result.filename
  return "Drop a file to get its link"
}

async function copyAndTell(value: string, what: string) {
  const ok = await writeClipboard(value)
  toast(ok ? `Copied ${what}` : `Copy failed: ${what}`)
}
