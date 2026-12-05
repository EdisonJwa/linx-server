package server

import (
	"net/http"
	"sort"
	"strings"

	"github.com/andreimarcu/linx-server/internal/web"
)

// authMode reports how this instance takes its keys, in the words state.ts
// uses: no keys, a header, or HTTP Basic.
func authMode() string {
	if Config.AuthFile == "" {
		return "none"
	}
	if Config.BasicAuth {
		return "basic"
	}
	return "header"
}

// siteName is the instance's display name: the configured name, or the
// request's host without its port, as the old templates used.
func siteName(r *http.Request) string {
	if Config.SiteName != "" {
		return Config.SiteName
	}
	if r == nil {
		return ""
	}
	return strings.Split(r.Host, ":")[0]
}

// newSiteState builds the site description for one request. Every href is
// absolute from the instance's own prefix, so an instance under /linx/ writes
// /linx/... everywhere.
func newSiteState(r *http.Request) web.Site {
	site := web.Site{
		Name:          siteName(r),
		Path:          Config.SitePath,
		SelifPath:     Config.SelifPath,
		URL:           getSiteURL(r),
		Auth:          authMode(),
		ForceRandom:   Config.ForceRandomFilename,
		MaxSize:       Config.MaxSize,
		RemoteUploads: Config.RemoteUploads,
		Expiry:        make([]web.ExpiryOption, 0, len(defaultExpiryList)+1),
		Nav:           make([]web.NavLink, 0, 3+len(customPagesNames)),
	}

	for _, option := range listExpirationTimes() {
		site.Expiry = append(site.Expiry, web.ExpiryOption{
			Seconds: option.Seconds,
			Label:   option.Human,
		})
	}
	if len(site.Expiry) > 0 {
		site.Expiry[len(site.Expiry)-1].Default = true
	}

	// An instance that takes keys only as a header sends the home and paste
	// pages to the API page (server.go), so it does not offer them in the
	// navigation either, as the previous templates did not.
	if authMode() != "header" {
		site.Nav = append(site.Nav,
			web.NavLink{Href: Config.SitePath, Label: "Upload"},
			web.NavLink{Href: Config.SitePath + "paste/", Label: "Paste"},
		)
	}
	site.Nav = append(site.Nav, web.NavLink{Href: Config.SitePath + "API/", Label: "API"})

	// The old navigation sorted custom pages by their file name; keep that
	// order so the menu does not shuffle between requests.
	names := make([]string, 0, len(customPagesNames))
	for name := range customPagesNames {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		site.Nav = append(site.Nav, web.NavLink{
			Href:  Config.SitePath + name + "/",
			Label: customPagesNames[name],
		})
	}

	return site
}
