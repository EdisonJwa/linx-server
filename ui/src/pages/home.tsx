import { UploadWidget } from "@/components/upload-widget"
import { bytes } from "@/lib/format"
import type { Site } from "@/lib/state"

// The front page is the application: one screen holding the upload window. There is no
// introduction, no explanation of how linx works, no second list of links and no closing pitch: a
// person who opens an instance has come to use it. The heading and its one line state what the page
// does and the limit it works under; the window's title bar carries the instance's name.
//
// The screen is exactly the viewport, so the target, the options and the result are in view
// without a scroll.
export function HomePage({ site }: { site: Site }) {
  return (
    <main id="top" className="app" tabIndex={-1}>
      <section className="app__screen" aria-labelledby="app-title">
        <div className="wrap app__wrap">
          <header className="app__head">
            <h1 id="app-title" className="app__title">Upload</h1>
            <p className="app__lead">Up to {bytes(site.maxSize)} a file, removed when its time is up.</p>
          </header>
          <UploadWidget site={site} />
        </div>
      </section>
    </main>
  )
}
