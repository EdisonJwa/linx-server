// One status line for the whole page (the copy buttons' confirmations and other short results): a
// live region outside any button, because a button's children are presentational and what sits in
// them is not reliably announced.
let region: HTMLElement | null = null

export function announce(message: string) {
  if (!region) {
    region = document.createElement('div')
    region.className = 'sr-only'
    region.setAttribute('role', 'status')
    region.setAttribute('aria-live', 'polite')
    document.body.append(region)
  }
  // clear first, so the same message twice in a row is read again
  region.textContent = ''
  requestAnimationFrame(() => {
    region!.textContent = message
  })
}
