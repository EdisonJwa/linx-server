import { CopyButton } from "@/components/ui/copy-button"
import { bytes } from "@/lib/format"
import { customPageHtml } from "@/lib/html"
import { ToolPage } from "@/components/tool-page"
import { defaultExpiry, type Site } from "@/lib/state"

// The API page: what a script can do with this instance, in the instance's own words (its address,
// its size limit, and the way it takes keys). The text keeps a reading column of its own; from a wide
// screen an index stands beside it.
export function ApiPage({ site }: { site: Site }) {
  const address = site.url.replace(/\/$/, "")
  const randomName = site.forceRandom ? "7z4h4ut" : "myphoto"
  // The server's own default when Linx-Expiry is left out: the last choice it offers (never, when
  // it offers no limit).
  const omittedExpiry = defaultExpiry(site)
  const expiryNote = omittedExpiry && omittedExpiry.seconds > 0
    ? `Seconds until the file is removed. Left out, the instance's default of ${omittedExpiry.label} applies.`
    : "Seconds until the file is removed. Left out, it never expires."
  // The key goes where the instance reads it: a header, or the HTTP Basic password (the user name
  // is not read). Without keys, no command carries one.
  const keyLine = site.auth === "header" ? ' -H "Linx-Api-Key: mysecretkey"' : site.auth === "basic" ? ' -u "anyuser:mysecretkey"' : ""

  const sections = [
    ...(site.auth !== "none" ? [{ id: "api-keys", label: "Keys" }] : []),
    { id: "api-upload", label: "Upload a file" },
    { id: "api-overwrite", label: "Overwrite a file" },
    { id: "api-delete", label: "Delete a file" },
    { id: "api-ask", label: "Ask about a file" },
    { id: "api-paste", label: "A paste" },
  ]

  // the index of the page: beside the text from 1200 (the nav), the page's own closed list under
  // its head below that (the details)
  const index = (
    <ol>
      {sections.map((section) => (
        <li key={section.id}><a href={`#${section.id}`}>{section.label}</a></li>
      ))}
    </ol>
  )

  return (
    <ToolPage site={site} current="api">
      <div className="api-layout">
        <nav className="api-index" aria-label="On this page">
          <p className="api-index__title">On this page</p>
          {index}
        </nav>
        <article className="prose api">
          <header className="section-head">
            <h1>The API</h1>
            <p>Everything this page does, with curl or any HTTP client. Files up to {bytes(site.maxSize)}.</p>
          </header>
          <details className="api-toc">
            <summary>On this page</summary>
            {index}
          </details>

          <p>
            <a className="link" href="https://github.com/andreimarcu/linx-client">linx-client</a> wraps these calls for the command line.
          </p>

          {site.auth !== "none" ? (
            <>
              <h2 id="api-keys">Keys</h2>
              {site.auth === "header" ? (
                <>
                  <p>This instance takes uploads and deletes only with a key. Send it in the <code>Linx-Api-Key</code> header.</p>
                  <Code label="Command" copyName="Copy the key header example" wrap>{`curl -H "Linx-Api-Key: mysecretkey" ${address}/upload/`}</Code>
                </>
              ) : (
                <>
                  <p>This instance takes uploads and deletes only with its password, sent as HTTP Basic. The user name is not read.</p>
                  <Code label="Command" copyName="Copy the HTTP Basic example" wrap>{`curl -u "anyuser:mysecretkey" ${address}/upload/`}</Code>
                </>
              )}
            </>
          ) : null}

          <h2 id="api-upload">Upload a file</h2>
          <p>One PUT to <code>{address}/upload/</code> answers with the file's address, or with JSON when the <code>Accept: application/json</code> header is sent.</p>
          <Code label="Command" copyName="Copy the upload command" wrap>{`curl${keyLine} -T myphoto.jpg ${address}/upload/`}</Code>
          <Code label="Answer" copyName="Copy the address of the uploaded file" wrap>{`${address}/${randomName}.jpg`}</Code>
          <p>With an expiry of 20 minutes and JSON back:</p>
          <Code label="Command" copyName="Copy the upload command with an expiry" wrap>{`curl${keyLine}${site.forceRandom ? "" : ' -H "Linx-Randomize: yes"'} -H "Linx-Expiry: 1200" -H "Accept: application/json" -T myphoto.jpg ${address}/upload/`}</Code>
          <p>Optional headers:</p>
          <dl className="api__headers">
            {site.forceRandom ? null : <><dt>Linx-Randomize: yes</dt><dd>Replace the name with random characters; the extension stays.</dd></>}
            <dt>Linx-Expiry: 1200</dt><dd>{expiryNote}</dd>
            <dt>Linx-Delete-Key: mysecret</dt><dd>Choose the deletion key yourself; it needs at least 8 characters.</dd>
            <dt>Linx-Access-Key: mysecret</dt><dd>Ask for a password before the file opens; at least 8 characters.</dd>
          </dl>
          <p>The JSON answer:</p>
          <Code label="JSON" copyName="Copy the JSON answer">{`{
  "url": "${address}/f34h4iu.jpg",
  "direct_url": "${address}/selif/f34h4iu.jpg",
  "filename": "f34h4iu.jpg",
  "delete_key": "...",
  "expiry": "1735689600",
  "size": "204800",
  "mimetype": "image/jpeg",
  "sha256sum": "..."
}`}</Code>

          <h2 id="api-overwrite">Overwrite a file</h2>
          <p>Upload to the same name with the file's deletion key:</p>
          <Code label="Command" copyName="Copy the overwrite command" wrap>{`curl${keyLine} -H "Linx-Delete-Key: mysecret" -T myphoto.jpg ${address}/upload/myphoto.jpg`}</Code>

          <h2 id="api-delete">Delete a file</h2>
          <Code label="Command" copyName="Copy the delete command" wrap>{`curl${keyLine} -H "Linx-Delete-Key: mysecret" -X DELETE ${address}/myphoto.jpg`}</Code>

          <h2 id="api-ask">Ask about a file</h2>
          <Code label="Command" copyName="Copy the command that asks about a file" wrap>{`curl -H "Accept: application/json" ${address}/myphoto.jpg`}</Code>

          <h2 id="api-paste">A paste</h2>
          <p>
            Text goes as a form POST to <code>{address}/upload</code>: <code>content</code>, and optionally <code>filename</code>,{" "}
            <code>extension</code>, <code>expires</code>, <code>randomize</code> and <code>access_key</code>. With{" "}
            <code>extension=auto</code> the type is read from the text. A chosen <code>access_key</code> needs at least 8 characters.
          </p>
          <p>
            The answer is a <code>303</code> to the paste&rsquo;s page, or JSON with the <code>Accept: application/json</code> header.
            curl sends neither an Origin nor a Referer header, so it sends <code>X-Requested-With</code> instead.
          </p>
          <Code label="Command" copyName="Copy the paste command" wrap>{`curl${keyLine} -H "X-Requested-With: curl" -s -o /dev/null -w '%{redirect_url}\\n' --data-urlencode "content@notes.txt" -d "filename=notes" -d "extension=auto" ${address}/upload`}</Code>
          <Code label="Answer" copyName="Copy the address of the paste" wrap>{`${address}/notes.md`}</Code>
        </article>
      </div>
    </ToolPage>
  )
}

// One block of the page: the bar says whether it is a command to run or an answer to read, and the
// copy button says which one it copies, so no two blocks share a name. A command wraps at the column's
// edge; an answer (JSON) keeps its own lines and scrolls sideways.
function Code({ children, label, copyName, wrap = false }: { children: string; label: string; copyName: string; wrap?: boolean }) {
  return (
    <div className={wrap ? "codeblock codeblock--wrap" : "codeblock"}>
      <div className="codeblock__bar">
        <span className="ui-dots" aria-hidden="true"><i></i><i></i><i></i></span>
        <span>{label}</span>
        <CopyButton value={children} name={copyName} />
      </div>
      <pre className="codeblock__pre"><code>{children}</code></pre>
    </div>
  )
}

export function CustomPage({ site, name, html }: { site: Site; name: string; html: string }) {
  // The server rendered this page's markdown and sanitized it (bluemonday). The page owns its one
  // h1: the document's authored title becomes it, and every other heading steps down under it.
  return (
    <ToolPage site={site} current="custom" name={name}>
      <article className="prose" dangerouslySetInnerHTML={{ __html: customPageHtml(html, name) }} />
    </ToolPage>
  )
}
