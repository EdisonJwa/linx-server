package server

import (
	"context"
	"crypto/tls"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/http/fcgi"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/andreimarcu/linx-server/auth/apikeys"
	"github.com/andreimarcu/linx-server/backends"
	"github.com/andreimarcu/linx-server/backends/localfs"
	"github.com/andreimarcu/linx-server/backends/s3"
	"github.com/andreimarcu/linx-server/cleanup"
	"github.com/andreimarcu/linx-server/internal/config"
	"github.com/andreimarcu/linx-server/internal/middleware"
)

var Config config.Config

var remoteAuthKeys *apikeys.KeySet
var apiAuthKeys *apikeys.KeySet
var metaStorageBackend backends.MetaStorageBackend
var storageBackend backends.StorageBackend
var serverTLS *tls.Config
var customPages = make(map[string]string)
var customPagesNames = make(map[string]string)

// namePattern is the historical route name pattern. It is applied to every
// PathValue("name") so a wildcard can never smuggle a slash or a dot segment
// past the storage backend.
var namePattern = regexp.MustCompile(`^[a-z0-9-\.]+$`)

func validName(name string) bool {
	return name != "." && name != ".." && namePattern.MatchString(name)
}

func guardName(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !validName(r.PathValue("name")) {
			notFoundHandler(w, r)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// exact appends {$} to a prefix ending in "/" so it only matches the prefix
// itself instead of the whole subtree.
func exact(prefix string) string {
	if strings.HasSuffix(prefix, "/") {
		return prefix + "{$}"
	}
	return prefix
}

// normalizeSelifPath validates -selifpath and returns it in the "name/" form
// the routes expect. An empty value keeps the default; anything that is not a
// single clean path segment is refused at startup instead of panicking later.
func normalizeSelifPath(value string) string {
	if value == "" {
		value = "selif"
	}
	segment := strings.Trim(value, "/")
	if segment == "" || segment == "." || segment == ".." || strings.ContainsAny(segment, `/\`) {
		log.Fatalf("Invalid -selifpath value %q: must be a single path segment, for example \"selif\"", value)
	}
	return segment + "/"
}

// torrentName extracts the file name from a GET {site}{name}/torrent path.
// The torrent route is dispatched before the ServeMux because ServeMux refuses
// to register "GET /{name}/torrent" next to "GET /selif/{name}" (they overlap at
// "/selif/torrent" and neither is more specific).
func torrentName(requestPath string) (string, bool) {
	if !strings.HasPrefix(requestPath, Config.SitePath) {
		return "", false
	}
	rest := strings.TrimPrefix(requestPath, Config.SitePath)

	// The direct-file, paste, API, asset and remote-upload routes were
	// registered before the torrent regex by the old router, so they keep
	// winning these ambiguous paths.
	if rest == strings.TrimSuffix(Config.SelifPath, "/")+"/torrent" {
		return "", false
	}
	for _, prefix := range []string{"paste/", "API/", "static/", "assets/", "app/"} {
		if strings.HasPrefix(rest, prefix) {
			return "", false
		}
	}
	if Config.RemoteUploads && strings.HasPrefix(rest, "upload/") {
		return "", false
	}

	name, ok := strings.CutSuffix(rest, "/torrent")
	if !ok || name == "" || strings.Contains(name, "/") {
		return "", false
	}
	return name, true
}

func torrentRoute(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, ok := torrentName(r.URL.Path)
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		// The path names a torrent route, so a method it does not answer is a
		// refusal on a known address (405), not a missing page (404).
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			methodNotAllowedHandler(w, r)
			return
		}
		if !validName(name) {
			notFoundHandler(w, r)
			return
		}
		r.SetPathValue("name", name)
		fileTorrentHandler(w, r)
	})
}

func setup() http.Handler {
	for _, header := range Config.AddHeaders {
		name, _, ok := strings.Cut(header, ": ")
		if !ok || strings.TrimSpace(name) == "" {
			log.Fatalf("Invalid -addheader value %q: expected \"Name: value\"", header)
		}
	}

	// The TLS settings are checked at start-up even when serving plain http,
	// so a typo in the config is heard at once rather than on the day https
	// is switched on.
	var tlsErr error
	serverTLS, tlsErr = serverTLSConfig(Config.TLSMinVersion, Config.TLSPostQuantum)
	if tlsErr != nil {
		log.Fatal(tlsErr)
	}

	// make directories if needed
	err := os.MkdirAll(Config.FilesDir, 0755)
	if err != nil {
		log.Fatal("Could not create files directory:", err)
	}

	err = os.MkdirAll(Config.MetaDir, 0700)
	if err != nil {
		log.Fatal("Could not create metadata directory:", err)
	}
	// MkdirAll does not tighten a directory that already exists. Metadata holds
	// delete and access keys in plaintext, so an existing directory is narrowed
	// too. A filesystem that cannot represent the mode (Windows) ignores it, and
	// a hosted directory the process does not own (a bind mount in a container,
	// a volume owned by the host's uid) cannot be narrowed from inside: the
	// server says so and runs, because refusing to start would turn a stricter
	// mode someone can set from outside into an outage.
	if err = os.Chmod(Config.MetaDir, 0700); err != nil && runtime.GOOS != "windows" {
		log.Printf("Could not restrict metadata directory permissions: %v "+
			"(metadata holds plaintext delete and access keys; let the server's uid own %s, or set its mode to 0700)",
			err, Config.MetaDir)
	}

	if Config.SiteURL != "" {
		// ensure siteURL ends wth '/'
		if lastChar := Config.SiteURL[len(Config.SiteURL)-1:]; lastChar != "/" {
			Config.SiteURL = Config.SiteURL + "/"
		}

		parsedUrl, err := url.Parse(Config.SiteURL)
		if err != nil {
			log.Fatal("Could not parse siteurl:", err)
		}

		Config.SitePath = parsedUrl.Path
	} else {
		Config.SitePath = "/"
	}
	if Config.SitePath == "" {
		Config.SitePath = "/"
	}
	if !strings.HasSuffix(Config.SitePath, "/") {
		Config.SitePath = Config.SitePath + "/"
	}

	Config.SelifPath = normalizeSelifPath(Config.SelifPath)

	if Config.S3Bucket != "" {
		storageBackend = s3.NewS3Backend(Config.S3Bucket, Config.S3Region, Config.S3Endpoint, Config.S3ForcePathStyle)
	} else {
		storageBackend = localfs.NewLocalfsBackend(Config.MetaDir, Config.FilesDir)
		if Config.CleanupEveryMinutes > 0 {
			go cleanup.PeriodicCleanup(time.Duration(Config.CleanupEveryMinutes)*time.Minute, Config.FilesDir, Config.MetaDir, Config.NoLogs)
		}

	}

	// The built web interface is embedded in the binary. Load it before any
	// route exists: a build with no manifest is not a server that can draw a
	// page, so it must fail here with the command that fixes it.
	uiWebFiles()

	// Routing setup
	sitePath := Config.SitePath
	selifPath := Config.SelifPath
	mux := http.NewServeMux()
	registered := make(map[string]bool)
	addRoute := func(pattern string, handler http.Handler) {
		if registered[pattern] {
			log.Printf("Warning: duplicate route %q ignored", pattern)
			return
		}
		registered[pattern] = true
		mux.Handle(pattern, handler)
	}

	if Config.AuthFile == "" || Config.BasicAuth {
		addRoute("GET "+exact(sitePath), http.HandlerFunc(indexHandler))
		addRoute("GET "+sitePath+"paste/", http.HandlerFunc(pasteHandler))
	} else {
		addRoute("GET "+exact(sitePath), http.RedirectHandler(sitePath+"API", http.StatusSeeOther))
		addRoute("GET "+sitePath+"paste/", http.RedirectHandler(sitePath+"API/", http.StatusSeeOther))
	}
	addRoute("GET "+sitePath+"paste", http.RedirectHandler(sitePath+"paste/", http.StatusMovedPermanently))

	addRoute("GET "+sitePath+"API/", http.HandlerFunc(apiDocHandler))
	addRoute("GET "+sitePath+"API", http.RedirectHandler(sitePath+"API/", http.StatusMovedPermanently))

	remoteAuthKeys = nil
	if Config.RemoteUploads {
		addRoute("POST "+sitePath+"upload/remote", http.HandlerFunc(uploadRemote))
		addRoute("GET "+sitePath+"upload", http.HandlerFunc(uploadRemote))
		addRoute("GET "+sitePath+"upload/", http.HandlerFunc(uploadRemote))

		if Config.RemoteAuthFile != "" {
			remoteAuthKeys = apikeys.MustLoadAuthKeys(Config.RemoteAuthFile)
		}
	}

	addRoute("POST "+sitePath+"upload", http.HandlerFunc(uploadPostHandler))
	addRoute("POST "+sitePath+"upload/", http.HandlerFunc(uploadPostHandler))
	addRoute("PUT "+sitePath+"upload", http.HandlerFunc(uploadPutHandler))
	addRoute("PUT "+sitePath+"upload/", http.HandlerFunc(uploadPutHandler))
	addRoute("PUT "+sitePath+"upload/{name}", http.HandlerFunc(uploadPutHandler))

	addRoute("DELETE "+sitePath+"{name}", guardName(http.HandlerFunc(deleteHandler)))

	// The built interface. assets/ and app/ are subtrees; the icon, the
	// link-preview image and robots.txt are fixed names at the instance's root.
	// The bare subtree paths ("/assets", "/app") are registered as not-found so
	// ServeMux does not turn them into a redirect to the directory.
	addRoute("GET "+sitePath+"assets", http.HandlerFunc(notFoundHandler))
	addRoute("GET "+sitePath+"assets/", http.HandlerFunc(webAssetHandler))
	addRoute("GET "+sitePath+"app", http.HandlerFunc(notFoundHandler))
	addRoute("GET "+sitePath+"app/", http.HandlerFunc(webAssetHandler))
	addRoute("GET "+sitePath+"favicon.svg", http.HandlerFunc(webAssetHandler))
	addRoute("GET "+sitePath+"share.jpg", http.HandlerFunc(webAssetHandler))
	addRoute("GET "+sitePath+"robots.txt", http.HandlerFunc(webAssetHandler))
	addRoute("GET "+sitePath+"{name}", guardName(http.HandlerFunc(fileAccessHandler)))
	addRoute("POST "+sitePath+"{name}", guardName(http.HandlerFunc(fileAccessHandler)))
	addRoute("GET "+sitePath+selifPath+"{name}", guardName(http.HandlerFunc(fileServeHandler)))
	addRoute("GET "+sitePath+selifPath+"{$}", http.HandlerFunc(unauthorizedHandler))
	addRoute("GET "+sitePath+strings.TrimSuffix(selifPath, "/"), http.HandlerFunc(unauthorizedHandler))

	if Config.CustomPagesDir != "" {
		initializeCustomPages(Config.CustomPagesDir)
		for fileName := range customPagesNames {
			handler := makeCustomPageHandler(fileName)
			addRoute("GET "+sitePath+fileName, handler)
			addRoute("GET "+sitePath+fileName+"/{$}", handler)
		}
	}

	// The GET subtree renders the site's own 404 page for unknown paths. It is
	// method-specific on purpose: a method-neutral catch-all would swallow the
	// 405 and Allow responses ServeMux produces for known paths. siteNotFound
	// below tells an unknown address (404) from a wrong method (405).
	catchAlls := []string{"GET " + sitePath}
	addRoute("GET "+sitePath, http.HandlerFunc(notFoundHandler))
	if sitePath != "/" {
		addRoute("GET /", http.HandlerFunc(notFoundHandler))
		catchAlls = append(catchAlls, "GET /")
	}

	// middleware, outermost first: realIP, requestLogger, recoverer,
	// ContentSecurityPolicy, AddHeaders, apikeys
	var handler http.Handler = middleware.SiteNotFound(mux, catchAlls, http.HandlerFunc(notFoundHandler))
	handler = torrentRoute(handler)
	handler = middleware.RejectUncleanPaths(handler, http.HandlerFunc(notFoundHandler))
	handler = middleware.AddHeaders(Config.AddHeaders)(handler)
	handler = middleware.ContentSecurityPolicy(middleware.CSPOptions{
		Policy:         Config.ContentSecurityPolicy,
		ReferrerPolicy: Config.ReferrerPolicy,
		Frame:          Config.XFrameOptions,
	})(handler)

	if Config.AuthFile != "" {
		// Keep a copy of the keys for routes that must enforce the API key
		// themselves (the remote-upload GET is exempt from the middleware's
		// method-based pass-through).
		apiAuthKeys = apikeys.MustLoadAuthKeys(Config.AuthFile)
		handler = apikeys.NewApiKeysMiddleware(apikeys.AuthOptions{
			AuthFile:      Config.AuthFile,
			UnauthMethods: []string{"GET", "HEAD", "OPTIONS", "TRACE"},
			BasicAuth:     Config.BasicAuth,
			SiteName:      Config.SiteName,
			SitePath:      Config.SitePath,
		})(handler)
	} else {
		apiAuthKeys = nil
	}

	handler = middleware.Recoverer(handler)
	if !Config.NoLogs {
		handler = middleware.RequestLogger(handler)
	}
	if Config.RealIP {
		handler = middleware.RealIP(handler)
	}

	return handler
}

// newHTTPServer builds the stdlib server used for HTTP and HTTPS. The main
// session adds TLS-specific configuration here.
func newHTTPServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
}

// Main runs the server: it parses the flags and the config file, builds the
// handler and serves it over HTTP, HTTPS or FastCGI until a signal arrives.
// dist is the built interface tree (the root embeds ui/dist); identity is the
// build's version line.
func Main(dist fs.FS, identity string) {
	webDist = dist
	buildIdentity = identity

	parseFlags()

	// The build's identity is the first line of the log, before anything can
	// fail, so an operator's report says which binary is running.
	log.Printf("linx-server %s", buildIdentity)

	handler := setup()

	if Config.FastCGI {
		var listener net.Listener
		var err error
		if Config.Bind[0] == '/' {
			// UNIX path
			listener, err = net.ListenUnix("unix", &net.UnixAddr{Name: Config.Bind, Net: "unix"})
			cleanup := func() {
				log.Print("Removing FastCGI socket")
				os.Remove(Config.Bind)
			}
			defer cleanup()
			sigs := make(chan os.Signal, 1)
			signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
			go func() {
				sig := <-sigs
				log.Print("Signal: ", sig)
				cleanup()
				os.Exit(0)
			}()
		} else {
			listener, err = net.Listen("tcp", Config.Bind)
		}
		if err != nil {
			log.Fatal("Could not bind: ", err)
		}
		if len(Config.Bind) > 0 && Config.Bind[0] == '/' {
			// ListenUnix creates the socket at the process umask, often
			// world-accessible. Only the web server's group should connect.
			if err = os.Chmod(Config.Bind, 0660); err != nil {
				log.Fatal("Could not set fastcgi socket permissions: ", err)
			}
		}

		log.Printf("Serving over fastcgi, bound on %s", Config.Bind)
		fcgi.Serve(listener, handler)
		return
	}

	server := newHTTPServer(Config.Bind, handler)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		// Restore the default handlers so a second signal terminates the
		// process instead of waiting for the graceful shutdown.
		stop()

		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Printf("Shutdown error: %v", err)
		}
	}()

	var err error
	if Config.CertFile != "" {
		server.TLSConfig = serverTLS
		log.Printf("Serving over https, bound on %s (%s)", Config.Bind, tlsDescription(serverTLS))
		err = server.ListenAndServeTLS(Config.CertFile, Config.KeyFile)
	} else {
		log.Printf("Serving over http, bound on %s", Config.Bind)
		err = server.ListenAndServe()
	}
	if err == http.ErrServerClosed {
		<-shutdownDone
	} else if err != nil {
		log.Fatal(err)
	}
}
