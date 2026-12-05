import { LockIcon } from "lucide-react"
import { Button } from "@/components/ui/button"
import { ToolPage } from "@/components/tool-page"
import { Field } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import type { AccessState, ErrorState, Site } from "@/lib/state"

// A file behind an access password. The form is a plain one: it posts to the server, which opens the
// file for this browser or comes back here with the reason it did not.
export function AccessPage({ site, page }: { site: Site; page: AccessState }) {
  return (
    <ToolPage site={site} narrow>
      <div className="card access">
        <span className="access__icon" aria-hidden="true"><LockIcon /></span>
        <h1 className="t-h3">{page.name} needs a password</h1>
        <p>Ask the person who shared the file for its password. The server stores it with the file.</p>
        <form method="post" action={page.unlockPath}>
          <Field label="Password" htmlFor="access-key" error={page.error}>
            <Input
              id="access-key"
              name="access_key"
              type="password"
              autoComplete="off"
              required
              autoFocus
              aria-invalid={page.error ? true : undefined}
            />
          </Field>
          <Button type="submit" className="access__submit">Open file</Button>
        </form>
      </div>
    </ToolPage>
  )
}

const ERROR_LINE: Record<number, string> = {
  400: "The request was not complete.",
  401: "A password or a key is missing.",
  403: "This is not allowed.",
  404: "There is nothing at this address.",
  405: "That method does not work here.",
  413: "The file is over the limit.",
  500: "Something went wrong on the server.",
  502: "The server could not be reached.",
  503: "The server is busy.",
}

export function ErrorPage({ page, site }: { page: ErrorState; site: Site }) {
  return (
    <ToolPage site={site} narrow>
      <div className="error">
        <p className="error__code">{page.status}</p>
        <h1 className="t-h2">{page.title}</h1>
        <p className="t-lead">{page.message || ERROR_LINE[page.status] || "It may work again in a moment."}</p>
        <div className="btn-row">
          <Button asChild><a href={site.path}>Go to the front page</a></Button>
          {page.status === 401 && site.auth !== "none" ? (
            <Button variant="secondary" asChild><a href={site.path + "API/"}>Read about keys</a></Button>
          ) : null}
        </div>
      </div>
    </ToolPage>
  )
}
