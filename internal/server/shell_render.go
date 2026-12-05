package server

import (
	"html/template"
	"net/http"

	"github.com/andreimarcu/linx-server/internal/web"
	"github.com/dustin/go-humanize"
)

// shellView is the shell's view type (internal/web).
type shellView = web.View

// pageKind reports the kind a page state declares. It is used so the shell's
// noscript branch always matches the state the app will read.
func pageKind(page any) string {
	switch state := page.(type) {
	case *web.KindPage:
		return state.Kind
	case *web.FilePage:
		return state.Kind
	case *web.AccessPage:
		return state.Kind
	case *web.ErrorPage:
		return state.Kind
	case *web.CustomPage:
		return state.Kind
	}
	return ""
}

// pageTitle builds the document title: the instance's name, then the page's.
func pageTitle(r *http.Request, suffix string) string {
	name := siteName(r)
	if suffix == "" {
		return name
	}
	return name + " - " + suffix
}

// homeTitle is the front page's title: the instance's name, as the page itself shows it.
func homeTitle(r *http.Request) string {
	return siteName(r)
}

// pageURL is the page's public address for og:url. It is omitted where the
// page state does not carry a path (a custom page's name is its title, not its
// route; an error page has no address of its own).
func pageURL(r *http.Request, page any) string {
	base := getSiteURL(r)

	switch state := page.(type) {
	case *web.KindPage:
		switch state.Kind {
		case "home":
			return base
		case "paste":
			return base + "paste/"
		case "api":
			return base + "API/"
		}
	case *web.FilePage:
		if state.File != nil {
			return base + state.File.Name
		}
	case *web.AccessPage:
		return base + state.Name
	}

	return ""
}

// renderPage draws the shell for one page: it marshals the state, executes the
// template into a buffer (so a template error cannot leave half a status line
// on the wire), then writes the whole document with the page's status.
func renderPage(w http.ResponseWriter, r *http.Request, status int, page any, view *shellView) error {
	view.Site = newSiteState(r)
	view.Page = page
	view.Kind = pageKind(page)
	view.OGImage = Config.SitePath + "share.jpg"
	view.OGURL = pageURL(r, page)
	view.Theme = themeCookie(r)

	entry := uiWebFiles().entry()
	view.EntryModule = entry.File
	if len(entry.CSS) > 0 {
		view.EntryCSS = entry.CSS[0]
	}

	if view.Description == "" {
		view.Description = siteDescription
	}
	if view.MaxSizeHuman == "" {
		view.MaxSizeHuman = humanize.Bytes(uint64(Config.MaxSize))
	}

	stateJSON, err := web.Marshal(web.AppState{Page: page, Site: view.Site})
	if err != nil {
		return err
	}
	view.StateJSON = template.JS(stateJSON)

	document, err := web.Render(view)
	if err != nil {
		return err
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(document)
	return nil
}

// themeCookie is the visitor's stored theme choice: "light" or "dark" from
// the cookie the interface writes, empty for anything else (the system's
// choice, which the palette follows through prefers-color-scheme).
func themeCookie(r *http.Request) string {
	cookie, err := r.Cookie("linx-theme")
	if err != nil {
		return ""
	}
	if cookie.Value == "light" || cookie.Value == "dark" {
		return cookie.Value
	}
	return ""
}
