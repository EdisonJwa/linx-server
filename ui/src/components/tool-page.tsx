import type { ReactNode } from "react"
import { isNavCurrent, type Page, type Site } from "@/lib/state"

// The frame of every page that is not the first: the same wrap as the header, the words under it,
// and one slim foot with the instance's links. The foot stays at the bottom of the screen when the
// page is shorter than it.
export function ToolPage({
  site,
  children,
  narrow = false,
  current,
  name,
}: {
  site: Site
  children: ReactNode
  narrow?: boolean
  /** the page being shown, so the foot marks its own link */
  current?: Page["kind"]
  /** a custom page's name, which is what its link says */
  name?: string
}) {
  return (
    <main id="top" className="tool" tabIndex={-1}>
      <div className={narrow ? "wrap narrow" : "wrap"}>{children}</div>
      {site.nav.length ? (
        <footer className="footer closing tool-foot">
          {/* the foot shares the page's own line even when the words are narrow: a reader finds it
              where the header starts */}
          <div className="wrap">
            <nav className="tool-foot__links" aria-label="This instance">
              {site.nav.map((link) => (
                <a
                  key={link.href}
                  href={link.href}
                  aria-current={current && isNavCurrent(link.href, site, current, name) ? "page" : undefined}
                >
                  {link.label}
                </a>
              ))}
            </nav>
          </div>
        </footer>
      ) : null}
    </main>
  )
}
