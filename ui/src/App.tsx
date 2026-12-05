import { useEffect } from "react"
import { SiteNav } from "@/components/site-nav"
import { Toaster } from "@/components/ui/sonner"
import { HomePage } from "@/pages/home"
import { FilePage } from "@/pages/file"
import { PastePage } from "@/pages/paste"
import { ApiPage, CustomPage } from "@/pages/api"
import { AccessPage, ErrorPage } from "@/pages/status"
import { loadKit } from "@/kit"
import type { AppState } from "@/lib/state"

// One page per address: the server draws the shell and the state, the app mounts what the state
// names. Links between pages are plain links.
export function App({ state }: { state: AppState }) {
  const { page, site } = state
  useEffect(() => {
    loadKit(site.path).catch((err) => console.error(err))
  }, [site.path])

  switch (page.kind) {
    case "home":
      return (
        <>
          <SiteNav site={site} page={page} />
          <HomePage site={site} />
          <Toaster />
        </>
      )
    case "paste":
      return (
        <>
          <SiteNav site={site} page={page} />
          <PastePage site={site} />
          <Toaster />
        </>
      )
    case "file":
      return (
        <>
          <SiteNav site={site} page={page} />
          <FilePage site={site} file={page.file} />
          <Toaster />
        </>
      )
    case "access":
      return (
        <>
          <SiteNav site={site} page={page} />
          <AccessPage site={site} page={page} />
          <Toaster />
        </>
      )
    case "error":
      return (
        <>
          <SiteNav site={site} page={page} />
          <ErrorPage site={site} page={page} />
          <Toaster />
        </>
      )
    case "api":
      return (
        <>
          <SiteNav site={site} page={page} />
          <ApiPage site={site} />
          <Toaster />
        </>
      )
    case "custom":
      return (
        <>
          <SiteNav site={site} page={page} />
          <CustomPage site={site} name={page.name} html={page.html} />
          <Toaster />
        </>
      )
  }
}
