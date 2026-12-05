// The server's API from the browser: uploads with progress, a paste, a delete. The shapes are the
// ones the handlers answer (upload.go generateJSONresponse, pages.go oopsHandler: {"error": "..."}).
import type { Site } from './state.ts'
import { bytes } from './format.ts'

export type ApiErrorCode = 'http' | 'unauthorized' | 'too-large' | 'empty' | 'network' | 'aborted' | 'bad-response'

export class ApiError extends Error {
  readonly code: ApiErrorCode
  readonly status: number

  constructor(message: string, code: ApiErrorCode, status = 0) {
    super(message)
    this.name = 'ApiError'
    this.code = code
    this.status = status
  }
}

export type UploadOptions = {
  expiry: number
  randomize: boolean
  accessKey?: string
  deleteKey?: string
  apiKey?: string
}

// The shortest access password or custom delete key the server accepts for a
// new upload (internal/server/keys.go). A file that already has a shorter one
// can still be opened or deleted with it.
export const MIN_KEY_LENGTH = 8

/** Whether a chosen key is too short for the server to accept. */
export function keyTooShort(key: string): boolean {
  return key !== "" && [...key].length < MIN_KEY_LENGTH
}

/**
 * A password for an access-protected file: 24 characters from an alphabet
 * without look-alikes (no 0/O, 1/l/I), drawn from the browser's CSPRNG.
 * Long enough that guessing it is not the way in, and easy to read aloud or
 * type from a note.
 */
export function generateKey(length = 24): string {
  const alphabet = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
  const bytes = new Uint32Array(length)
  crypto.getRandomValues(bytes)
  let key = ""
  for (const b of bytes) key += alphabet[b % alphabet.length]
  return key
}

export type UploadResult = {
  url: string
  directUrl: string
  filename: string
  deleteKey: string
  accessKey: string
  expiry: number
  size: number
  mimetype: string
  sha256sum: string
}

export type PasteOptions = {
  filename: string
  extension: string
  expiry: number
  accessKey?: string
  apiKey?: string
}

export type Progress = { fraction: number; sent: number; length: number }

const num = (v: unknown) => {
  const n = Number(v)
  return Number.isFinite(n) ? n : 0
}
const str = (v: unknown) => (typeof v === 'string' ? v : '')

const BAD_RESPONSE = 'The server sent an answer the page cannot read.'

/** A JSON object out of a response body, or null when the body is something else. */
function jsonObject(text: string): Record<string, unknown> | null {
  const trimmed = text.trim()
  if (!trimmed.startsWith('{')) return null
  try {
    const value: unknown = JSON.parse(trimmed)
    return value !== null && typeof value === 'object' && !Array.isArray(value) ? (value as Record<string, unknown>) : null
  } catch {
    return null
  }
}

/**
 * The server's own words out of an error answer: {"error": "...", "code": "..."} on a current
 * server, or a line of plain text on an older one. An HTML error page (an older server answering
 * a browser request) is a page, not a message, and is left out.
 */
function errorInfo(text: string): { message: string; code: string } {
  const json = jsonObject(text)
  if (json) return { message: str(json.error), code: str(json.code) }
  const plain = text.trim()
  if (!plain || plain.startsWith('<') || plain.startsWith('{') || plain.startsWith('[')) {
    return { message: '', code: '' }
  }
  return { message: plain.replace(/^Could not upload file:\s*/, ''), code: '' }
}

function isAbortError(err: unknown): boolean {
  return err !== null && typeof err === 'object' && 'name' in err && (err as { name?: unknown }).name === 'AbortError'
}

function parseResult(raw: unknown): UploadResult {
  const r = (raw ?? {}) as Record<string, unknown>
  if (!str(r.filename) || !str(r.url)) throw new ApiError(BAD_RESPONSE, 'bad-response')
  return {
    url: str(r.url),
    directUrl: str(r.direct_url),
    filename: str(r.filename),
    deleteKey: str(r.delete_key),
    accessKey: str(r.access_key),
    expiry: num(r.expiry),
    size: num(r.size),
    mimetype: str(r.mimetype),
    sha256sum: str(r.sha256sum),
  }
}

/** A successful answer's body as the result it names. */
function parseBody(text: string): UploadResult {
  const json = jsonObject(text)
  if (!json) throw new ApiError(BAD_RESPONSE, 'bad-response')
  return parseResult(json)
}

/** The server's own words out of an error answer, with a fallback for a body that has none. */
function responseError(status: number, text: string, unauthorized: string): ApiError {
  const info = errorInfo(text)
  let message = info.message
  if (!message) message = status === 401 ? unauthorized : `The server answered ${status}.`
  return new ApiError(message, status === 401 ? 'unauthorized' : 'http', status)
}

/** The server's own words out of an XHR error answer: {"error": "..."} or a line of text. */
function errorFrom(xhr: XMLHttpRequest): ApiError {
  const status = xhr.status
  const info = errorInfo(xhr.responseText || '')
  if (status === 401) return new ApiError(info.message || 'This upload needs an API key.', 'unauthorized', status)
  return new ApiError(
    info.message || (status ? `The server answered ${status}.` : 'The server could not be reached.'),
    status ? 'http' : 'network',
    status,
  )
}

function authHeaders(xhr: XMLHttpRequest, apiKey?: string) {
  xhr.setRequestHeader('Accept', 'application/json')
  if (apiKey) xhr.setRequestHeader('Linx-Api-Key', apiKey)
}

/** One file as one PUT to /upload/<name>, reporting progress as it goes. */
export function uploadFile(
  site: Site,
  file: File,
  opts: UploadOptions,
  onProgress: (p: Progress) => void,
  signal?: AbortSignal,
): Promise<UploadResult> {
  return new Promise((resolve, reject) => {
    if (file.size === 0) {
      reject(new ApiError('The file is empty.', 'empty', 400))
      return
    }
    if (file.size > site.maxSize) {
      reject(new ApiError(`The file is larger than the ${bytes(site.maxSize)} limit.`, 'too-large', 413))
      return
    }
    if (signal?.aborted) {
      reject(new ApiError('The upload was canceled.', 'aborted'))
      return
    }
    const xhr = new XMLHttpRequest()
    const abort = () => {
      xhr.abort()
      reject(new ApiError('The upload was canceled.', 'aborted'))
    }
    signal?.addEventListener('abort', abort, { once: true })
    xhr.open('PUT', site.path + 'upload/' + encodeURIComponent(file.name))
    authHeaders(xhr, opts.apiKey)
    if (opts.randomize) xhr.setRequestHeader('Linx-Randomize', 'yes')
    if (opts.expiry > 0) xhr.setRequestHeader('Linx-Expiry', String(opts.expiry))
    if (opts.accessKey) xhr.setRequestHeader('Linx-Access-Key', opts.accessKey)
    if (opts.deleteKey) xhr.setRequestHeader('Linx-Delete-Key', opts.deleteKey)
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable) onProgress({ fraction: e.loaded / e.total, sent: e.loaded, length: e.total })
    }
    xhr.onerror = () => {
      signal?.removeEventListener('abort', abort)
      reject(new ApiError('The upload did not reach the server.', 'network'))
    }
    xhr.onabort = () => {
      signal?.removeEventListener('abort', abort)
      reject(new ApiError('The upload was canceled.', 'aborted'))
    }
    xhr.onload = () => {
      signal?.removeEventListener('abort', abort)
      if (xhr.status >= 200 && xhr.status < 300) {
        try {
          resolve(parseBody(xhr.responseText))
        } catch (err) {
          reject(err instanceof ApiError ? err : new ApiError(BAD_RESPONSE, 'bad-response'))
        }
      } else {
        reject(errorFrom(xhr))
      }
    }
    xhr.send(file)
  })
}

/** Text as a urlencoded POST to /upload: the paste form's own route. */
export async function pasteText(
  site: Site,
  content: string,
  opts: PasteOptions,
  signal?: AbortSignal,
): Promise<UploadResult> {
  const form = new URLSearchParams()
  if (opts.filename) form.set('filename', opts.filename)
  if (opts.extension) form.set('extension', opts.extension)
  if (opts.expiry > 0) form.set('expires', String(opts.expiry))
  if (opts.accessKey) form.set('access_key', opts.accessKey)
  form.set('content', content)
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (opts.apiKey) headers['Linx-Api-Key'] = opts.apiKey
  let res: Response
  try {
    res = await fetch(site.path + 'upload', { method: 'POST', headers, body: form, signal, credentials: 'same-origin' })
  } catch (err) {
    if (isAbortError(err)) throw new ApiError('The paste was canceled.', 'aborted')
    throw new ApiError('The paste did not reach the server.', 'network')
  }
  const text = await res.text()
  if (!res.ok) throw responseError(res.status, text, 'This paste needs an API key.')
  return parseBody(text)
}

/**
 * Remove an upload with its deletion key. The delete route answers 401 with JSON when it refuses a
 * key: code "api_key_required" when the instance wants an API key, "invalid_delete_key" when the
 * deletion key itself is wrong. The server's error line is shown, and older servers (an HTML page)
 * fall back to a plain sentence.
 */
export async function deleteFile(site: Site, filename: string, deleteKey: string, apiKey?: string, signal?: AbortSignal): Promise<void> {
  const headers: Record<string, string> = { Accept: 'application/json', 'Linx-Delete-Key': deleteKey }
  if (apiKey) headers['Linx-Api-Key'] = apiKey
  let res: Response
  try {
    res = await fetch(site.path + encodeURIComponent(filename), { method: 'DELETE', headers, signal, credentials: 'same-origin' })
  } catch (err) {
    if (isAbortError(err)) throw new ApiError('The delete was canceled.', 'aborted')
    throw new ApiError('The delete did not reach the server.', 'network')
  }
  if (res.ok) return
  const info = errorInfo(await res.text())
  let message = info.message
  if (!message) {
    if (res.status === 401) {
      message = info.code === 'api_key_required'
        ? 'This delete needs an API key.'
        : info.code === 'invalid_delete_key'
          ? 'The deletion key is wrong.'
          : 'The deletion key was refused.'
    } else {
      message = 'The file was not deleted.'
    }
  }
  throw new ApiError(message, res.status === 401 ? 'unauthorized' : 'http', res.status)
}

/**
 * Ask the server to fetch a URL and store it (only when the instance allows remote uploads). A POST
 * keeps the URL out of the query string; a browser request must say who it is (X-Requested-With), as
 * the server refuses a state-changing browser request that carries neither Origin nor Referer.
 */
export async function uploadRemote(
  site: Site,
  url: string,
  opts: Pick<UploadOptions, 'expiry' | 'randomize' | 'accessKey' | 'apiKey'>,
  signal?: AbortSignal,
): Promise<UploadResult> {
  const body = new URLSearchParams({ url })
  if (opts.randomize) body.set('randomize', 'yes')
  if (opts.expiry > 0) body.set('expiry', String(opts.expiry))
  if (opts.accessKey) body.set('access_key', opts.accessKey)
  const headers: Record<string, string> = {
    Accept: 'application/json',
    'Content-Type': 'application/x-www-form-urlencoded',
    'X-Requested-With': 'linx',
  }
  if (opts.apiKey) headers['Linx-Api-Key'] = opts.apiKey
  let res: Response
  try {
    res = await fetch(site.path + 'upload/remote', {
      method: 'POST',
      headers,
      body,
      signal,
      credentials: 'same-origin',
      cache: 'no-store',
    })
  } catch (err) {
    if (isAbortError(err)) throw new ApiError('The fetch was canceled.', 'aborted')
    throw new ApiError('The request did not reach the server.', 'network')
  }
  const text = await res.text()
  if (!res.ok) throw responseError(res.status, text, 'This fetch needs an API key.')
  return parseBody(text)
}

/**
 * With HTTP Basic keys the browser keeps the key itself. A HEAD to /auth makes it ask for the key
 * when it has none, and answers 401 while the visitor still holds back: true once it may go on.
 * An abort while the browser is asking (the visitor canceled the upload meanwhile) is canceled,
 * not a missing key.
 */
export async function askBrowserAuth(site: Site, signal?: AbortSignal): Promise<boolean> {
  if (signal?.aborted) throw new ApiError('The request was canceled.', 'aborted')
  try {
    const res = await fetch(site.path + 'auth', { method: 'HEAD', signal, credentials: 'same-origin', cache: 'no-store' })
    if (signal?.aborted) throw new ApiError('The request was canceled.', 'aborted')
    return res.status !== 401
  } catch (err) {
    if (err instanceof ApiError) throw err
    if (signal?.aborted || isAbortError(err)) throw new ApiError('The request was canceled.', 'aborted')
    return false
  }
}

export { parseResult }
