// The server renders markdown and custom pages to HTML and sanitizes it (bluemonday). The page
// still owns its one h1, so a document's headings step down one level; every attribute, ids
// included, stays exactly as the server wrote it.

/** Step every heading in sanitized HTML down one level (h1 becomes h2, h6 stays h6). */
export function demoteHeadings(html: string): string {
  return html.replace(/<(\/?)h([1-6])(\s[^>]*)?>/gi, (_match: string, close: string, level: string, attrs?: string) => {
    const next = Math.min(6, Number(level) + 1)
    return `<${close}h${next}${attrs ?? ""}>`
  })
}

/**
 * A custom page's first h1 is its title, rendered as the page's own h1; the rest of the document
 * keeps its headings. Without one, the page's name becomes the title.
 */
export function customPageParts(html: string): { title?: string; body: string } {
  const match = /<h1(\s[^>]*)?>([\s\S]*?)<\/h1>/i.exec(html)
  if (!match) return { body: html }
  return {
    title: match[2],
    body: html.slice(0, match.index) + html.slice(match.index + match[0].length),
  }
}

/** A plain string as text inside HTML: a custom page's name when it has no title of its own. */
export function escapeHtml(text: string): string {
  return text.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;")
}

/**
 * The whole document a custom page shows: its authored h1 (or its name, as text), then the rest of
 * the sanitized HTML with every heading stepped down under that one h1.
 */
export function customPageHtml(html: string, name: string): string {
  const { title, body } = customPageParts(html)
  return `<h1>${title ?? escapeHtml(name)}</h1>${demoteHeadings(body)}`
}
