import * as React from "react"
import { Toaster as Sonner, type ToasterProps } from "sonner"

// shadcn/ui's Toaster (sonner) on the kit's tokens: a small panel in the page's colours, announced by
// its own live region. Toasts carry short, non-critical results; the page keeps the same information.
function Toaster(props: ToasterProps) {
  return (
    <Sonner
      className="toaster"
      position="bottom-center"
      toastOptions={{
        classNames: { toast: "toast" },
      }}
      style={
        {
          "--normal-bg": "var(--surface)",
          "--normal-text": "var(--ink)",
          "--normal-border": "var(--line)",
          "--border-radius": "var(--r-md)",
        } as React.CSSProperties
      }
      {...props}
    />
  )
}

export { Toaster }
