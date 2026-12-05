// The page's state: the server renders it into <script type="application/json" id="linx-state">
// and the app reads it before it mounts. One shape for every page the server draws.

export type ExpiryOption = { seconds: number; label: string }
export type AuthMode = 'none' | 'header' | 'basic'
export type FileKind =
  | 'image'
  | 'video'
  | 'audio'
  | 'pdf'
  | 'text'
  | 'markdown'
  | 'story'
  | 'file'

export type Site = {
  name: string
  /** the instance's path prefix, "/" or "/linx/" */
  path: string
  /** the direct-serve path under it ("selif/") */
  selifPath: string
  /** the public base URL, with the path prefix */
  url: string
  auth: AuthMode
  forceRandom: boolean
  maxSize: number
  remoteUploads: boolean
  expiry: ExpiryOption[]
  nav: { href: string; label: string }[]
}

export type FileInfo = {
  name: string
  size: number
  sizeHuman: string
  mimeType: string
  /** unix seconds, 0 when the file never expires */
  expiryUnix: number
  expiryHuman: string
  sha256: string
  kind: FileKind
  directUrl: string
  torrentUrl: string
  /** the listing of an archive, else null */
  archiveFiles: string[] | null
  /** the text of a text, markdown or story file, else absent */
  content?: string
  /** the highlight language of a text file */
  language?: string
  /** a story file's lines, quoted and unquoted */
  lines?: string[]
  /** the file's extension without the dot ("story" for a story) */
  extension?: string
  /** the file sits behind an access password, which this browser has given */
  protected?: boolean
}

export type AccessState = { kind: 'access'; name: string; unlockPath: string; error?: string }
export type ErrorState = { kind: 'error'; status: number; title: string; message: string }

export type Page =
  | { kind: 'home' }
  | { kind: 'paste' }
  | { kind: 'file'; file: FileInfo }
  | AccessState
  | ErrorState
  | { kind: 'api' }
  | { kind: 'custom'; name: string; html: string }

export type AppState = { page: Page; site: Site }

const STATE_ID = 'linx-state'

/**
 * The expiry the server applies when a request leaves it out: the last choice it offers. The
 * server marks that option as its default (0, "never", when no maximum is configured).
 */
export function defaultExpiry(site: Site): ExpiryOption | undefined {
  return site.expiry.at(-1)
}

/** Join the instance's prefix with a path ("paste/", "upload/", a file name). */
export function siteUrl(site: Site, path = ''): string {
  return site.path + path
}

/** The path the document was served from; undefined where there is no document (tests). */
export function currentPathname(): string | undefined {
  return typeof window === 'undefined' ? undefined : window.location.pathname
}

const cleanPath = (value: string) => {
  // The browser percent-encodes a path ("About Us" becomes "About%20Us"); the nav href is the
  // server's own text. Decoding both makes the two comparable without changing a slash.
  let decoded = value
  try {
    decoded = decodeURI(value)
  } catch {
    /* not valid percent-encoding: compare the text as it is */
  }
  return decoded.replace(/\/+$/, '') || '/'
}

/** A path relative to the instance's prefix, or null when it is outside that prefix. */
function siteRelative(value: string, site: Site): string | null {
  const target = cleanPath(value)
  const base = cleanPath(site.path)
  if (target === base) return ''
  if (base !== '/' && target.startsWith(base + '/')) return target.slice(base.length + 1)
  if (base === '/') return target.replace(/^\/+/, '')
  if (!target.startsWith('/')) return target.replace(/^\/+/, '')
  return null
}

/**
 * Whether a nav link points at the page being shown. The link's path is taken against the
 * instance's prefix, so "/linx/paste/" is the paste page of a site at "/linx/" and a "/paste/"
 * outside that prefix is not. A custom page is marked by the address the browser is actually on,
 * not by guessing a route from its display name ("About us" is served at "about_us/").
 */
export function isNavCurrent(
  href: string,
  site: Site,
  current: Page['kind'],
  name?: string,
  pathname: string | undefined = currentPathname(),
): boolean {
  const relative = siteRelative(href, site)
  if (relative === null) return false

  const last = relative.split('/').pop() ?? ''
  switch (current) {
    case 'home':
      return relative === ''
    case 'paste':
      return last.toLowerCase() === 'paste'
    case 'api':
      return last.toLowerCase() === 'api'
    case 'custom': {
      if (pathname) {
        const shown = siteRelative(pathname, site)
        if (shown !== null) return shown === relative
      }
      // no address to compare (a test or a lab): the display name is all there is
      const named = (name ?? '').trim().toLowerCase()
      return named !== '' && (
        last.toLowerCase() === named ||
        last.toLowerCase() === named.replace(/\s+/g, '_') ||
        last.toLowerCase() === named.replace(/\s+/g, '-')
      )
    }
    default:
      return false
  }
}

export function readState(doc: Document = document): AppState {
  const node = doc.getElementById(STATE_ID)
  if (!node?.textContent) throw new Error('The page carries no state.')
  const state = JSON.parse(node.textContent) as AppState
  if (!state.site || !state.page?.kind) throw new Error('The page state is incomplete.')
  return state
}
