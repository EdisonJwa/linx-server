import { CheckIcon, CopyIcon } from "lucide-react"
import * as React from "react"
import { announce } from "@/lib/announce"
import { Button } from "@/components/ui/button"
import { cn } from "cn"

// A button that copies one value and says so in words. It never disables while it shows its
// feedback and keeps its box; the page's status line carries the result to a screen reader.
// `name` says what is copied ("Copy link to notes.txt"): several bare "Copy" buttons are
// indistinguishable to a screen reader, so it is required.
export function CopyButton({
  value,
  name,
  copiedWords = "Copied",
  size = "icon-sm",
  variant = "secondary",
  onCopied,
  className,
  children,
  ...props
}: Omit<React.ComponentProps<"button">, "value"> & {
  value: string
  name: string
  /** what the status line says after a copy: "Copied" + what was copied */
  copiedWords?: string
  onCopied?: () => void
  size?: "default" | "sm" | "icon" | "icon-sm"
  variant?: "default" | "secondary" | "outline" | "ghost" | "destructive" | "link"
}) {
  const [state, setState] = React.useState<"idle" | "done" | "failed">("idle")
  const timer = React.useRef<ReturnType<typeof setTimeout>>(undefined)
  React.useEffect(() => () => clearTimeout(timer.current), [])

  const copy = async () => {
    const ok = await writeClipboard(value)
    setState(ok ? "done" : "failed")
    clearTimeout(timer.current)
    timer.current = setTimeout(() => setState("idle"), 2000)
    if (ok) {
      announce(`${copiedWords}: ${whatIsCopied(name)}`)
      onCopied?.()
    } else {
      announce("Copy failed. Select the text and copy it yourself.")
    }
  }

  return (
    <Button type="button" variant={variant} size={size} onClick={copy} aria-label={name} data-state={state} className={cn(className)} {...props}>
      {state === "done" ? <CheckIcon aria-hidden="true" /> : <CopyIcon aria-hidden="true" />}
      {children}
    </Button>
  )
}

// "Copy link to notes.txt" -> "link to notes.txt"
function whatIsCopied(name: string) {
  return name.replace(/^copy\s+/i, "")
}

/** The Clipboard API, else a selected field: the page may be plain http://, where the API is absent. */
export async function writeClipboard(value: string): Promise<boolean> {
  if (navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(value)
      return true
    } catch {
      /* no permission or no user activation: the selection below */
    }
  }
  const field = document.createElement("textarea")
  field.value = value
  field.setAttribute("readonly", "")
  field.style.position = "fixed"
  field.style.opacity = "0"
  document.body.append(field)
  field.select()
  let ok = false
  try {
    ok = document.execCommand("copy")
  } catch {
    ok = false
  }
  field.remove()
  return ok
}
