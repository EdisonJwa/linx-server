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

/** Join the instance's prefix with a path ("paste/", "upload/", a file name). */
export function siteUrl(site: Site, path = ''): string {
  return site.path + path
}

/**
 * Whether a nav link points at the page being shown. The link's path is taken against the
 * instance's prefix, so "/linx/paste/" is the paste page of a site at "/linx/" and a "/paste/"
 * outside that prefix is not.
 */
export function isNavCurrent(href: string, site: Site, current: Page['kind'], name?: string): boolean {
  const clean = (value: string) => value.replace(/\/+$/, '') || '/'
  const target = clean(href)
  const base = clean(site.path)
  let relative: string
  if (target === base) relative = ''
  else if (base !== '/' && target.startsWith(base + '/')) relative = target.slice(base.length + 1)
  else if (base === '/') relative = target.replace(/^\/+/, '')
  else if (!target.startsWith('/')) relative = target.replace(/^\/+/, '')
  else return false

  const last = relative.split('/').pop() ?? ''
  switch (current) {
    case 'home':
      return relative === ''
    case 'paste':
      return last.toLowerCase() === 'paste'
    case 'api':
      return last.toLowerCase() === 'api'
    case 'custom': {
      const named = (name ?? '').trim().toLowerCase()
      return named !== '' && (last.toLowerCase() === named || last.toLowerCase() === named.replace(/\s+/g, '-'))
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
