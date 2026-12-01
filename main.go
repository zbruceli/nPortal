// nPortal: a small self-hosted dashboard for NKN mainnet mining
// nodes and wallets. Single binary, standard library plus a pure-Go SQLite driver.
package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"flag"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

//go:embed web
var webFS embed.FS

func main() {
	mime.AddExtensionType(".webmanifest", "application/manifest+json")
	listen := flag.String("listen", envOr("PORTAL_LISTEN", "127.0.0.1:8080"), "address to listen on (use 0.0.0.0:8080 to expose on the network)")
	dataDir := flag.String("data", envOr("PORTAL_DATA", "./data"), "directory for the SQLite database (portal.db)")
	auth := flag.String("auth", os.Getenv("PORTAL_AUTH"), "optional basic auth credentials as user:password")
	interval := flag.Duration("interval", envDuration("PORTAL_INTERVAL", nodeInterval), "how often to check each node's RPC port (min 30s)")
	flag.Parse()
	if *interval < 30*time.Second {
		*interval = 30 * time.Second
	}
	nodeInterval = *interval

	store, err := OpenStore(*dataDir)
	if err != nil {
		log.Fatalf("open data dir: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	defer store.Close()

	mon := NewMonitor(store)
	mon.Run(ctx)

	mux := http.NewServeMux()
	(&API{store: store, mon: mon, ctx: ctx}).routes(mux)
	static, _ := fs.Sub(webFS, "web")
	mux.Handle("GET /", staticHandler(static))

	var h http.Handler = mux
	h = sameOrigin(h)
	if *auth != "" {
		h = basicAuth(h, *auth)
	} else if !isLoopback(*listen) {
		log.Printf("WARNING: listening on %s without -auth; anyone who can reach this port can edit your nodes and wallets", *listen)
	}

	srv := &http.Server{Addr: *listen, Handler: h, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
	}()
	log.Printf("nPortal listening on http://%s (data: %s, node checks every %s)", *listen, *dataDir, nodeInterval)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envDuration(k string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(os.Getenv(k)); err == nil {
		return d
	}
	return def
}

func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// staticHandler serves the embedded web UI. index.html references assets with
// a content hash (?v=...) so browsers can cache them long-term but always pick
// up new versions after an upgrade.
func staticHandler(static fs.FS) http.Handler {
	files := http.FileServerFS(static)
	sum := sha256.New()
	for _, f := range []string{"app.js", "style.css", "theme.js"} {
		b, _ := fs.ReadFile(static, f)
		sum.Write(b)
	}
	ver := hex.EncodeToString(sum.Sum(nil))[:10]
	idx, _ := fs.ReadFile(static, "index.html")
	idx = []byte(strings.NewReplacer(`app.js"`, `app.js?v=`+ver+`"`, `style.css"`, `style.css?v=`+ver+`"`, `theme.js"`, `theme.js?v=`+ver+`"`).Replace(string(idx)))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'")
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			w.Write(idx)
			return
		}
		if r.URL.Query().Get("v") == ver {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}

// sameOrigin rejects cross-site state-changing requests (CSRF protection for
// a portal that usually runs on localhost without auth).
func sameOrigin(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			// HTML forms can only POST, and only with form content types, so requiring
			// JSON blocks forged creates/edits. DELETE (and PUT) cannot be sent cross-site
			// without a CORS preflight, which this server never approves.
			hasBody := r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch
			if hasBody && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
				http.Error(w, "content type must be application/json", http.StatusUnsupportedMediaType)
				return
			}
			if o := r.Header.Get("Origin"); o != "" {
				u, err := url.Parse(o)
				if err != nil || u.Host != r.Host {
					http.Error(w, "cross-origin request rejected", http.StatusForbidden)
					return
				}
			}
		}
		h.ServeHTTP(w, r)
	})
}

func basicAuth(h http.Handler, creds string) http.Handler {
	user, pass, _ := strings.Cut(creds, ":")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || subtle.ConstantTimeCompare([]byte(u), []byte(user)) != 1 || subtle.ConstantTimeCompare([]byte(p), []byte(pass)) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="nPortal"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	})
}
