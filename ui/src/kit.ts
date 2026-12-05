// linx: the kit's scripts run once React has committed the page, so they find the markup they enhance
// (starter.html loads them at the end of <body>; an app renders later than that). They load one after
// another, in starter.html's order: dynamic module scripts otherwise run as each one arrives.
//
// Each is addressed under the instance's own path prefix ("/" or "/linx/"): a root-absolute
// "/assets/..." would miss an instance served from a subdirectory, and a page-relative one would
// miss a file page, whose address ("/linx/report.pdf") has no trailing slash to be relative to.
const KIT_SCRIPTS = ['assets/system.js', 'assets/motion/motion.js', 'assets/layout/layout.js']
let loaded: Promise<void> | null = null

function loadOne(src: string) {
  return new Promise<void>((resolve, reject) => {
    const s = document.createElement('script')
    s.type = 'module'
    s.src = src
    s.onload = () => resolve()
    s.onerror = () => reject(new Error(`kit script failed: ${src}`))
    document.head.append(s)
  })
}

export function loadKit(sitePath: string): Promise<void> {
  if (loaded) return loaded
  const base = sitePath.endsWith('/') ? sitePath : sitePath + '/'
  const scripts = KIT_SCRIPTS.map((script) => base + script)
  loaded = scripts.reduce(
    (chain, src) => (document.head.querySelector(`script[src="${src}"]`) ? chain : chain.then(() => loadOne(src))),
    Promise.resolve(),
  )
  return loaded
}
