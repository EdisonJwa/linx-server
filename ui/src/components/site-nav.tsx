import { useEffect, useRef, useState } from "react"
import { SunIcon, MoonIcon, MonitorIcon } from "lucide-react"
import { isNavCurrent, type Page, type Site } from "@/lib/state"
import { applyTheme, nextTheme, resolvedTheme, storedTheme, type Theme } from "@/lib/theme"

// The page's one fixed header (assets/system.css .nav), dealt nav-centre: the name on the left line,
// the words in the middle of the bar, the one main action on the right line. On a phone the words go
// into the sheet system.js opens. The mark is the dealt one (dots); an operator's own name replaces
// the word beside it.
export function SiteNav({ site, page }: { site: Site; page: Page }) {
  const headerRef = useRef<HTMLElement | null>(null)
  const onHome = page.kind === "home"
  // the theme the visitor chose ("system" follows the OS) and the one on screen now
  const [theme, setTheme] = useState<Theme>(() => storedTheme())
  const [shown, setShown] = useState<Theme>(() => resolvedTheme())

  // While the choice is "system", a change of the OS setting changes the page at once.
  useEffect(() => {
    const query = window.matchMedia("(prefers-color-scheme: dark)")
    const sync = () => setShown(resolvedTheme())
    sync()
    query.addEventListener("change", sync)
    return () => query.removeEventListener("change", sync)
  }, [theme])
  // The front page is the upload itself, so the bar does not repeat that action there. Elsewhere
  // the action leads back to it; an instance that takes keys only as a header sends the upload
  // page to the API page, so its action leads there under that name instead.
  const action = site.auth === "header"
    ? { href: site.path + "API/", label: "How to upload" }
    : onHome
      ? null
      : { href: site.path, label: "Upload a file" }

  // The kit's script owns the phone sheet (system.js nav: the .is-open class on the header, closed
  // again by its button, by Escape, by a link and by a wider screen). What it leaves open is done
  // here as that class comes and goes: the focus goes into the sheet, the page under it is closed to
  // the keyboard and to a screen reader, and on close the focus comes back to the button.
  useEffect(() => {
    const header = headerRef.current
    if (!header) return
    const toggle = header.querySelector<HTMLElement>(".nav__toggle")
    const links = header.querySelector<HTMLElement>(".nav__links")
    const actions = header.querySelector<HTMLElement>(".nav__actions")
    if (!toggle || !links || !actions) return
    const inSheet = (element: Element | null) => element !== null && (links.contains(element) || actions.contains(element))
    // what this closed, each with what it was before (something else may have closed it too)
    let closed: { element: HTMLElement; was: boolean }[] = []
    const sync = () => {
      if (header.classList.contains("is-open")) {
        if (!closed.length) {
          // everything outside the bar: the page's own content, and the link that skips to it
          for (const element of document.querySelectorAll<HTMLElement>("#root > :not(.nav), .skip-link")) {
            closed.push({ element, was: element.inert })
            element.inert = true
          }
        }
        // the first word of the sheet (or, on an instance that lists none, its one action)
        header.querySelector<HTMLElement>(".nav__links a, .nav__actions a")?.focus()
        return
      }
      for (const { element, was } of closed) element.inert = was
      closed = []
      // after a link's tap or a wider screen the button is gone or its page is leaving; only a
      // focus left inside the closed sheet comes back to the button
      if (inSheet(document.activeElement)) toggle.focus()
    }
    sync()
    const observer = new MutationObserver(sync)
    observer.observe(header, { attributes: true, attributeFilter: ["class"] })
    return () => {
      observer.disconnect()
      for (const { element, was } of closed) element.inert = was
    }
  }, [])

  return (
    <header className="nav nav--centre" ref={headerRef}>
      <div className="wrap nav__bar">
        <a className="skip-link" href="#top">Skip to content</a>
        <a className="nav__logo" href={site.path}>
          <span className="mark" data-mark="dots" aria-hidden="true"></span>
          {site.name}
        </a>
        <nav className="nav__links" id="site-links" aria-label="Main">
          {site.nav.map((link) => (
            <div className="nav__item" key={link.href}>
              <a
                className="nav__link"
                href={link.href}
                aria-current={
                  isNavCurrent(link.href, site, page.kind, page.kind === "custom" ? page.name : undefined) ? "page" : undefined
                }
              >
                {link.label}
              </a>
            </div>
          ))}
        </nav>
        <div className="nav__actions">
          {/* One button that walks system -> light -> dark; its label says the next step and its
              icon the one on screen. It sits before the main action, never beside the words. */}
          <button
            type="button"
            className="btn btn--ghost btn--icon nav__theme"
            aria-label={theme === "system" ? `Theme: the system's (${shown}). Switch to light.` : theme === "light" ? "Theme: light. Switch to dark." : "Theme: dark. Follow the system."}
            title={theme === "system" ? `Follows the system (${shown})` : theme === "light" ? "Light" : "Dark"}
            onClick={() => {
              const choice = nextTheme(theme)
              applyTheme(choice)
              setTheme(choice)
              setShown(resolvedTheme())
            }}
          >
            {shown === "dark" ? <MoonIcon aria-hidden="true" /> : theme === "system" ? <MonitorIcon aria-hidden="true" /> : <SunIcon aria-hidden="true" />}
          </button>
          {action ? <a className="btn btn--primary" href={action.href}>{action.label}</a> : null}
        </div>
        <button className="nav__toggle" type="button" aria-expanded="false" aria-controls="site-links" aria-label="Menu">
          <svg width="18" height="18" viewBox="0 0 18 18" aria-hidden="true"><path d="M2 5h14M2 13h14" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"/></svg>
        </button>
      </div>
    </header>
  )
}
