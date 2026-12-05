import type { ReactNode } from "react"

// The frame of every page that is not the first: the same wrap as the header and the page's own
// bottom air. The header already carries the instance's links, so the page ends on its content: no
// second list of links and no rule above them.
export function ToolPage({
  children,
  narrow = false,
}: {
  children: ReactNode
  narrow?: boolean
}) {
  return (
    <main id="top" className="tool" tabIndex={-1}>
      <div className={narrow ? "wrap narrow" : "wrap"}>{children}</div>
    </main>
  )
}
