package papilot

import (
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
)

// PanelAssets serves Papilot through the desktop asset origin. GeneralStore's
// own static files are resolved by Wails before reaching this handler.
func (m *Manager) PanelAssets() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case path == "/papilot/":
			path = "/"
		case path == "/favicon.png", path == "/apple-touch-icon.png",
			strings.HasPrefix(path, "/assets/"), strings.HasPrefix(path, "/api/"),
			strings.HasPrefix(path, "/review/"), strings.HasPrefix(path, "/invite/"), strings.HasPrefix(path, "/sign-in"):
		default:
			http.NotFound(w, r)
			return
		}

		m.mu.Lock()
		address := m.state.URL
		running := m.state.Running
		m.mu.Unlock()
		if !running {
			http.NotFound(w, r)
			return
		}
		target, _ := url.Parse(address)
		proxy := httputil.ReverseProxy{
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.SetURL(target)
				if path != r.URL.Path {
					pr.Out.URL.Path, pr.Out.URL.RawPath = path, ""
				}
				scheme := r.URL.Scheme
				if scheme == "" {
					scheme = "http"
					if r.TLS != nil {
						scheme = "https"
					}
				}
				if r.Header.Get("Origin") == scheme+"://"+r.Host {
					pr.Out.Header.Set("Origin", target.Scheme+"://"+target.Host)
				}
			},
		}
		proxy.ServeHTTP(w, r)
	})
}
