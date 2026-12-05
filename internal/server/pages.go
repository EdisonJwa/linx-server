package server

import (
	"encoding/json"
	"fmt"
	"github.com/andreimarcu/linx-server/internal/web"
	"html/template"
	"log"
	"net/http"
	"strings"
)

type RespType int

const (
	RespPLAIN RespType = iota
	RespJSON
	RespHTML
	RespAUTO
)

func indexHandler(w http.ResponseWriter, r *http.Request) {
	view := &shellView{Title: homeTitle(r)}
	if err := renderPage(w, r, http.StatusOK, &web.KindPage{Kind: "home"}, view); err != nil {
		log.Printf("render home page: %v", err)
		oopsHandler(w, r, RespHTML, "")
	}
}

func pasteHandler(w http.ResponseWriter, r *http.Request) {
	view := &shellView{Title: pageTitle(r, "Paste")}
	if err := renderPage(w, r, http.StatusOK, &web.KindPage{Kind: "paste"}, view); err != nil {
		oopsHandler(w, r, RespHTML, "")
	}
}

func apiDocHandler(w http.ResponseWriter, r *http.Request) {
	view := &shellView{Title: pageTitle(r, "API")}
	if err := renderPage(w, r, http.StatusOK, &web.KindPage{Kind: "api"}, view); err != nil {
		oopsHandler(w, r, RespHTML, "")
	}
}

func makeCustomPageHandler(fileName string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		pageName := customPagesNames[fileName]
		page := &web.CustomPage{
			Kind: "custom",
			Name: pageName,
			HTML: template.HTML(customPages[fileName]),
		}
		view := &shellView{Title: pageTitle(r, pageName)}
		if err := renderPage(w, r, http.StatusOK, page, view); err != nil {
			oopsHandler(w, r, RespHTML, "")
		}
	}
}

func notFoundHandler(w http.ResponseWriter, r *http.Request) {
	page := &web.ErrorPage{
		Kind:    "error",
		Status:  http.StatusNotFound,
		Title:   "404 Not Found",
		Message: "There is nothing at this address.",
	}
	view := &shellView{Title: pageTitle(r, page.Title)}
	if err := renderPage(w, r, http.StatusNotFound, page, view); err != nil {
		oopsHandler(w, r, RespHTML, "")
	}
}

func methodNotAllowedHandler(w http.ResponseWriter, r *http.Request) {
	page := &web.ErrorPage{
		Kind:    "error",
		Status:  http.StatusMethodNotAllowed,
		Title:   "405 Method Not Allowed",
		Message: "This address does not answer that request method.",
	}
	view := &shellView{Title: pageTitle(r, page.Title)}
	if err := renderPage(w, r, http.StatusMethodNotAllowed, page, view); err != nil {
		oopsHandler(w, r, RespHTML, "")
	}
}

func requestTimeoutHandler(w http.ResponseWriter, r *http.Request, rt RespType) {
	const msg = "The upload stopped before the file arrived."

	if rt == RespHTML {
		page := &web.ErrorPage{
			Kind:    "error",
			Status:  http.StatusRequestTimeout,
			Title:   "408 Request Timeout",
			Message: msg,
		}
		view := &shellView{Title: pageTitle(r, page.Title)}
		if err := renderPage(w, r, http.StatusRequestTimeout, page, view); err != nil {
			log.Printf("render request timeout page: %v", err)
			oopsHandler(w, r, RespHTML, "")
		}
		return
	} else if rt == RespPLAIN {
		w.WriteHeader(http.StatusRequestTimeout)
		fmt.Fprintf(w, "%s", msg)
		return
	} else if rt == RespJSON {
		js, _ := json.Marshal(map[string]string{
			"error": msg,
		})

		w.Header().Set("Content-Type", "application/json; charset=UTF-8")
		w.WriteHeader(http.StatusRequestTimeout)
		w.Write(js)
		return
	} else if rt == RespAUTO {
		if strings.EqualFold("application/json", r.Header.Get("Accept")) {
			requestTimeoutHandler(w, r, RespJSON)
		} else {
			requestTimeoutHandler(w, r, RespHTML)
		}
	}
}

func oopsHandler(w http.ResponseWriter, r *http.Request, rt RespType, msg string) {
	if msg == "" {
		msg = "Something went wrong on the server."
	}

	if rt == RespHTML {
		page := &web.ErrorPage{
			Kind:    "error",
			Status:  http.StatusInternalServerError,
			Title:   "500 Internal Server Error",
			Message: msg,
		}
		view := &shellView{Title: pageTitle(r, page.Title)}
		if err := renderPage(w, r, http.StatusInternalServerError, page, view); err != nil {
			// The shell itself could not be drawn; fall back to plain text so
			// the request still ends with one clean 500.
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprintf(w, "%s", msg)
		}
		return
	} else if rt == RespPLAIN {
		w.WriteHeader(500)
		fmt.Fprintf(w, "%s", msg)
		return
	} else if rt == RespJSON {
		js, _ := json.Marshal(map[string]string{
			"error": msg,
		})

		w.Header().Set("Content-Type", "application/json; charset=UTF-8")
		w.WriteHeader(500)
		w.Write(js)
		return
	} else if rt == RespAUTO {
		if strings.EqualFold("application/json", r.Header.Get("Accept")) {
			oopsHandler(w, r, RespJSON, msg)
		} else {
			oopsHandler(w, r, RespHTML, msg)
		}
	}
}

func badRequestHandler(w http.ResponseWriter, r *http.Request, rt RespType, msg string) {
	if rt == RespHTML {
		page := &web.ErrorPage{
			Kind:    "error",
			Status:  http.StatusBadRequest,
			Title:   "400 Bad Request",
			Message: msg,
		}
		view := &shellView{Title: pageTitle(r, page.Title)}
		if err := renderPage(w, r, http.StatusBadRequest, page, view); err != nil {
			log.Printf("render bad request page: %v", err)
			oopsHandler(w, r, RespHTML, "")
		}
		return
	} else if rt == RespPLAIN {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprintf(w, "%s", msg)
		return
	} else if rt == RespJSON {
		js, _ := json.Marshal(map[string]string{
			"error": msg,
		})

		w.Header().Set("Content-Type", "application/json; charset=UTF-8")
		w.WriteHeader(http.StatusBadRequest)
		w.Write(js)
		return
	} else if rt == RespAUTO {
		if strings.EqualFold("application/json", r.Header.Get("Accept")) {
			badRequestHandler(w, r, RespJSON, msg)
		} else {
			badRequestHandler(w, r, RespHTML, msg)
		}
	}
}

func unauthorizedHandler(w http.ResponseWriter, r *http.Request) {
	page := &web.ErrorPage{
		Kind:    "error",
		Status:  http.StatusUnauthorized,
		Title:   "401 Unauthorized",
		Message: "A password or a key is missing or wrong.",
	}
	view := &shellView{Title: pageTitle(r, page.Title)}
	if err := renderPage(w, r, http.StatusUnauthorized, page, view); err != nil {
		log.Printf("render unauthorized page: %v", err)
		oopsHandler(w, r, RespHTML, "")
	}
}
