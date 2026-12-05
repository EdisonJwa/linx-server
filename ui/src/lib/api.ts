// The server's API from the browser: uploads with progress, a paste, a delete. The shapes are the
// ones the handlers answer (upload.go generateJSONresponse, pages.go oopsHandler: {"error": "..."}).
import type { Site } from './state'
import { bytes } from './format'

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

function parseResult(raw: unknown): UploadResult {
  const r = (raw ?? {}) as Record<string, unknown>
  if (!str(r.filename) || !str(r.url)) throw new ApiError('The server sent an answer the page cannot read.', 'bad-response')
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

/** The server's own words out of an error answer: {"error": "..."} or a line of text. */
function errorFrom(xhr: XMLHttpRequest): ApiError {
  const status = xhr.status
  const text = (xhr.responseText || '').trim()
  let message = ''
  if (text.startsWith('{')) {
    try {
      message = str((JSON.parse(text) as Record<string, unknown>).error)
    } catch {
      /* not JSON after all: the text below */
    }
  }
  if (!message) message = text.replace(/^Could not upload file:\s*/, '')
  if (status === 401) return new ApiError('This upload needs an API key.', 'unauthorized', status)
  if (!message) message = status ? `The server answered ${status}.` : 'The server could not be reached.'
  return new ApiError(message, status ? 'http' : 'network', status)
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
    xhr.onerror = () => reject(new ApiError('The upload did not reach the server.', 'network'))
    xhr.onabort = () => reject(new ApiError('The upload was canceled.', 'aborted'))
    xhr.onload = () => {
      signal?.removeEventListener('abort', abort)
      if (xhr.status >= 200 && xhr.status < 300) {
        try {
          resolve(parseResult(JSON.parse(xhr.responseText)))
        } catch (err) {
          reject(err instanceof ApiError ? err : new ApiError('The server sent an answer the page cannot read.', 'bad-response'))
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
    if (err instanceof DOMException && err.name === 'AbortError') throw new ApiError('The paste was canceled.', 'aborted')
    throw new ApiError('The paste did not reach the server.', 'network')
  }
  const text = await res.text()
  if (!res.ok) {
    let message = ''
    try {
      message = str((JSON.parse(text) as Record<string, unknown>).error)
    } catch {
      /* plain text below */
    }
    message ||= text.trim() || `The server answered ${res.status}.`
    throw new ApiError(message.replace(/^Could not upload file:\s*/, ''), res.status === 401 ? 'unauthorized' : 'http', res.status)
  }
  return parseResult(JSON.parse(text))
}

/** Remove an upload with its deletion key. */
export async function deleteFile(site: Site, filename: string, deleteKey: string, apiKey?: string, signal?: AbortSignal): Promise<void> {
  const headers: Record<string, string> = { 'Linx-Delete-Key': deleteKey }
  if (apiKey) headers['Linx-Api-Key'] = apiKey
  const res = await fetch(site.path + encodeURIComponent(filename), { method: 'DELETE', headers, signal, credentials: 'same-origin' })
  if (!res.ok) {
    throw new ApiError(res.status === 401 ? 'This delete needs an API key.' : 'The file was not deleted.', res.status === 401 ? 'unauthorized' : 'http', res.status)
  }
}

/** Ask the server to fetch a URL and store it (only when the instance allows remote uploads). */
export async function uploadRemote(
  site: Site,
  url: string,
  opts: Pick<UploadOptions, 'expiry' | 'randomize' | 'accessKey' | 'apiKey'>,
  signal?: AbortSignal,
): Promise<UploadResult> {
  const query = new URLSearchParams({ url })
  if (opts.randomize) query.set('randomize', 'yes')
  if (opts.expiry > 0) query.set('expiry', String(opts.expiry))
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (opts.accessKey) headers['Linx-Access-Key'] = opts.accessKey
  if (opts.apiKey) headers['Linx-Api-Key'] = opts.apiKey
  let res: Response
  try {
    res = await fetch(site.path + 'upload?' + query, { headers, signal, credentials: 'same-origin', cache: 'no-store' })
  } catch (err) {
    if (err instanceof DOMException && err.name === 'AbortError') throw new ApiError('The fetch was canceled.', 'aborted')
    throw new ApiError('The request did not reach the server.', 'network')
  }
  const text = await res.text()
  if (!res.ok) {
    let message = ''
    try {
      message = str((JSON.parse(text) as Record<string, unknown>).error)
    } catch {
      /* plain text below */
    }
    throw new ApiError(message.replace(/^Could not upload file:\s*/, '') || `The server answered ${res.status}.`, res.status === 401 ? 'unauthorized' : 'http', res.status)
  }
  return parseResult(JSON.parse(text))
}

/**
 * With HTTP Basic keys the browser keeps the key itself. A HEAD to /auth makes it ask for the key
 * when it has none, and answers 401 while the visitor still holds back: true once it may go on.
 */
export async function askBrowserAuth(site: Site, signal?: AbortSignal): Promise<boolean> {
  try {
    const res = await fetch(site.path + 'auth', { method: 'HEAD', signal, credentials: 'same-origin', cache: 'no-store' })
    return res.status !== 401
  } catch {
    return false
  }
}

export { parseResult }
