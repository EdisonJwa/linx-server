import { useEffect, useState } from "react"
import { toast } from "sonner"
import { Button } from "@/components/ui/button"
import { CopyButton } from "@/components/ui/copy-button"
import { Field } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Switch } from "@/components/ui/switch"
import { Textarea } from "@/components/ui/textarea"
import { ApiError, askBrowserAuth, generateKey, keyTooShort, MIN_KEY_LENGTH, pasteText, type UploadResult } from "@/lib/api"
import { bytes, expiryWords } from "@/lib/format"
import type { TextKind } from "@/lib/detect"
import { ToolPage } from "@/components/tool-page"
import { defaultExpiry, type Site } from "@/lib/state"

type FieldName = "text" | "extension" | "password"
/** A problem with one field (shown under it) or with the request (shown above the button). */
type FormError = { field?: FieldName; message: string }
const FIELD_ID: Record<FieldName, string> = { text: "paste-text", extension: "paste-extension", password: "paste-access-key" }

// The paste page: a name, the text's type (read from the text itself unless you choose one), an
// expiry, the text, and the link that comes back.
export function PastePage({ site }: { site: Site }) {
  const [content, setContent] = useState("")
  const [filename, setFilename] = useState("")
  const [typeChoice, setTypeChoice] = useState("auto")
  const [customType, setCustomType] = useState("")
  const [guess, setGuess] = useState<TextKind | null>(null)
  const [picked, setPicked] = useState<TextKind | null>(null)
  const [expiry, setExpiry] = useState(() => defaultExpiry(site)?.seconds ?? 0)
  const [locked, setLocked] = useState(false)
  const [accessKey, setAccessKey] = useState("")
  const [apiKey, setApiKey] = useState(() => sessionStorage.getItem("linx-api-key") ?? "")
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<FormError | null>(null)
  const [result, setResult] = useState<UploadResult | null>(null)

  // The type is read from the text a moment after the writing stops. The module that reads it is
  // loaded here and nowhere else, so no other page carries it. The hint is derived while it renders
  // (an empty editor has nothing to read), and only the answer from the reader is state.
  useEffect(() => {
    if (!content.trim()) return
    let live = true
    const timer = setTimeout(() => {
      readText(content).then((kind) => { if (live) setGuess(kind) }, () => { if (live) setGuess(null) })
    }, 250)
    return () => {
      live = false
      clearTimeout(timer)
    }
  }, [content])

  const submit = async (event: React.FormEvent) => {
    event.preventDefault()
    // the reason goes under the field that was wrong in, which then takes the focus
    const fail = (field: FieldName, message: string) => {
      setError({ field, message })
      document.getElementById(FIELD_ID[field])?.focus()
    }
    if (!content.trim()) return fail("text", "Write something to paste.")
    if (locked && !accessKey) return fail("password", "Write the password, or turn the access password off.")
    if (locked && keyTooShort(accessKey)) return fail("password", `Use at least ${MIN_KEY_LENGTH} characters.`)
    setBusy(true)
    setError(null)
    try {
      let chosen: string
      if (typeChoice === "other") {
        chosen = customType.trim().replace(/^\.+/, "")
        if (!/^[A-Za-z0-9-]{1,16}$/.test(chosen)) return fail("extension", "Enter 1 to 16 letters, numbers, or hyphens, without the dot.")
      } else if (typeChoice === "auto") {
        chosen = (await readText(content)).extension
      } else {
        chosen = typeChoice
      }
      if (site.auth === "basic" && !(await askBrowserAuth(site))) throw new ApiError("This paste needs the instance's key.", "unauthorized", 401)
      const uploaded = await pasteText(site, content, {
        filename: site.forceRandom ? "" : filename.trim(),
        extension: chosen,
        expiry,
        accessKey: locked ? accessKey : undefined,
        apiKey: site.auth === "header" && apiKey ? apiKey : undefined,
      })
      setResult(uploaded)
      toast.success(`Pasted ${uploaded.filename}`, { description: `Expires ${expiryWords(uploaded.expiry)}.` })
    } catch (err) {
      setError({ message: err instanceof ApiError ? err.message : "The paste did not go through." })
    } finally {
      setBusy(false)
    }
  }

  const fieldError = (field: FieldName) => (error?.field === field ? error.message : undefined)
  // an empty editor has no guess to show; a guess the last edit left behind is not this text's
  const hint = typeHint(typeChoice, content.trim() ? guess : null)

  return (
    <ToolPage site={site} current="paste">
        <form className="paste__form" onSubmit={(event) => void submit(event)} noValidate>
          <header className="section-head paste__head">
            <h1>Write a paste</h1>
            <p>Text with its own link, {bytes(site.maxSize)} at most, removed when its time is up.</p>
          </header>

          {/* The order on every screen: the words, the text, the button, then what names and limits
              it. From a small laptop up the choices stand in a column beside the text and the button
              runs under the two (styles/components.css, .paste__form). */}
          <Field label="Text" htmlFor="paste-text" error={fieldError("text")} className="paste__editor-field">
            <Textarea
              id="paste-text"
              name="content"
              className="paste__editor"
              value={content}
              onChange={(event) => {
                setContent(event.target.value)
                if (error?.field === "text") setError(null)
              }}
              spellCheck={false}
              aria-invalid={error?.field === "text" ? true : undefined}
            />
          </Field>

          <div className="paste__side">
            <div className="paste__options">
              {!site.forceRandom ? (
                <Field label="Name" htmlFor="paste-name" hint="Leave it empty for a random name." className="paste__name">
                  <Input id="paste-name" name="filename" value={filename} onChange={(event) => setFilename(event.target.value)} autoComplete="off" spellCheck={false} />
                </Field>
              ) : null}
              <Field label="Type" htmlFor="paste-type" hint={hint}>
                <select
                  id="paste-type"
                  value={typeChoice}
                  onChange={(event) => {
                    const value = event.target.value
                    setTypeChoice(value)
                    // a type the list offered only because the text once read as it stays chosen: the
                    // option is kept until another one is picked, whatever the text reads as now
                    const chosen = value === guess?.extension ? guess : value === picked?.extension ? picked : null
                    setPicked(chosen && isExtraType(chosen) ? chosen : null)
                    if (error?.field === "extension") setError(null)
                  }}
                >
                  <option value="auto">Read it from the text</option>
                  <option value="txt">Plain text (.txt)</option>
                  <option value="md">Markdown (.md)</option>
                  {guess && isExtraType(guess) ? (
                    <option value={guess.extension}>{guess.name} (.{guess.extension})</option>
                  ) : null}
                  {picked && isExtraType(picked) && picked.extension !== guess?.extension ? (
                    <option value={picked.extension}>{picked.name} (.{picked.extension})</option>
                  ) : null}
                  <option value="other">Another type</option>
                </select>
              </Field>
              {typeChoice === "other" ? (
                <Field label="Extension" htmlFor="paste-extension" hint="Without the dot: py, json, go." error={fieldError("extension")}>
                  <Input
                    id="paste-extension"
                    value={customType}
                    onChange={(event) => {
                      setCustomType(event.target.value.replace(/^\.+/, ""))
                      if (error?.field === "extension") setError(null)
                    }}
                    autoComplete="off"
                    spellCheck={false}
                    aria-invalid={error?.field === "extension" ? true : undefined}
                  />
                </Field>
              ) : null}
              <Field label="Expires" htmlFor="paste-expiry">
                <select id="paste-expiry" name="expires" value={expiry} onChange={(event) => setExpiry(Number(event.target.value))}>
                  {site.expiry.map((option) => <option key={option.seconds} value={option.seconds}>{option.label}</option>)}
                </select>
              </Field>
              {site.auth === "header" ? (
                <Field label="API key" htmlFor="paste-api-key">
                  <Input id="paste-api-key" type="password" autoComplete="off" value={apiKey} onChange={(event) => { setApiKey(event.target.value); sessionStorage.setItem("linx-api-key", event.target.value) }} />
                </Field>
              ) : null}
            </div>

            <div className="paste__access">
              {/* one row: the label, the password it opens, the switch; the row is the control
                  height, and the field is always there (disabled until the switch is on), so
                  turning the switch on never moves the switch */}
              <div className="field field--row-across">
                <label htmlFor="paste-locked">Access password</label>
                <div className="field__with-action">
                  <Input
                    id="paste-access-key"
                    type="password"
                    autoComplete="off"
                    disabled={!locked}
                    aria-label="Access password"
                    placeholder={`At least ${MIN_KEY_LENGTH} characters`}
                    value={accessKey}
                    onChange={(event) => {
                      setAccessKey(event.target.value)
                      if (error?.field === "password") setError(null)
                    }}
                    aria-invalid={error?.field === "password" ? true : undefined}
                  />
                  <Button
                    type="button"
                    variant="secondary"
                    size="sm"
                    disabled={!locked}
                    onClick={() => { setAccessKey(generateKey()); setError(null) }}
                  >
                    Generate
                  </Button>
                </div>
                <Switch id="paste-locked" checked={locked} onCheckedChange={(value) => { setLocked(value); setError(null) }} />
              </div>
              {fieldError("password") ? <p className="field__error" role="alert">{fieldError("password")}</p> : null}
              <p className="field__hint">Limits who can open the paste; it does not encrypt it.</p>
            </div>
          </div>

          <div className="paste__submit">
            {error && !error.field ? <p className="field__error" role="alert">{error.message}</p> : null}
            <div className="btn-row">
              <Button type="submit" disabled={busy} aria-busy={busy || undefined}>Paste text</Button>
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
        </form>
    </ToolPage>
  )
}

let reader: Promise<typeof import("@/lib/detect")> | null = null

/** What a text reads as. The reader is fetched the first time it is asked for and kept. */
async function readText(text: string): Promise<TextKind> {
  reader ??= import("@/lib/detect")
  const { detectText, PLAIN } = await reader
  try {
    return detectText(text)
  } catch {
    return PLAIN
  }
}

/** A type the fixed options below "Read it from the text" do not already offer. */
function isExtraType(kind: TextKind) {
  return kind.extension !== "txt" && kind.extension !== "md"
}

function typeHint(choice: string, guess: TextKind | null) {
  if (choice !== "auto") return undefined
  if (!guess) return "Found as you write."
  return guess.extension === "txt" ? "Reads as plain text." : `Reads as ${guess.name} (.${guess.extension}).`
}
