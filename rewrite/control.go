package main

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"lanprojectsync/internal/engine"
	"lanprojectsync/internal/terminal"
)

type Control struct {
	app    *App
	server *http.Server
	token  string
	origin string
	URL    string
}

func NewControl(app *App) (*Control, error) {
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		return nil, e
	}
	c := &Control{app: app, token: engine.ID() + engine.ID(), origin: "http://" + listener.Addr().String()}
	c.URL = c.origin + "/#" + c.token
	assets, e := fs.Sub(assets, "frontend/dist")
	if e != nil {
		return nil, e
	}
	fileServer := http.FileServer(http.FS(assets))
	c.server = &http.Server{ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'")
		if r.Host != strings.TrimPrefix(c.origin, "http://") {
			http.Error(w, "访问被拒绝", 403)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			token := r.Header.Get("X-LPS-Token")
			if r.URL.Path == "/api/events" {
				token = r.URL.Query().Get("token")
			}
			origin := r.Header.Get("Origin")
			if !hmac.Equal([]byte(token), []byte(c.token)) || (origin != "" && origin != c.origin) || (r.URL.Path == "/api/action" || r.URL.Path == "/api/terminal") && origin != c.origin {
				http.Error(w, "请从软件重新打开网页版", 403)
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			expectedMethod := http.MethodGet
			if r.URL.Path == "/api/action" || r.URL.Path == "/api/terminal" {
				expectedMethod = http.MethodPost
			}
			if r.Method != expectedMethod {
				w.Header().Set("Allow", expectedMethod)
				http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
				return
			}
			switch r.URL.Path {
			case "/api/state":
				json.NewEncoder(w).Encode(app.State())
			case "/api/files":
				page, _ := strconv.Atoi(r.URL.Query().Get("page"))
				json.NewEncoder(w).Encode(app.Files(r.URL.Query().Get("id"), page))
			case "/api/fs/roots":
				json.NewEncoder(w).Encode(app.FileRoots())
			case "/api/fs/local":
				listing, err := app.LocalFiles(r.URL.Query().Get("path"))
				if err != nil {
					http.Error(w, err.Error(), 400)
					return
				}
				json.NewEncoder(w).Encode(listing)
			case "/api/fs/remote":
				listing, err := app.RemoteFiles(r.URL.Query().Get("project"), r.URL.Query().Get("path"))
				if err != nil {
					http.Error(w, err.Error(), 400)
					return
				}
				json.NewEncoder(w).Encode(listing)
			case "/api/action":
				if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
					http.Error(w, "请求格式无效", http.StatusUnsupportedMediaType)
					return
				}
				var cmd Command
				decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2*1024*1024))
				if decoder.Decode(&cmd) != nil {
					http.Error(w, "请求格式无效", 400)
					return
				}
				var extra any
				if err := decoder.Decode(&extra); err != io.EOF {
					http.Error(w, "请求格式无效", 400)
					return
				}
				if e := app.Action(cmd); e != nil {
					w.WriteHeader(400)
					json.NewEncoder(w).Encode(map[string]string{"error": e.Error()})
				} else {
					json.NewEncoder(w).Encode(map[string]bool{"ok": true})
				}
			case "/api/terminal":
				if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
					http.Error(w, "请求格式无效", http.StatusUnsupportedMediaType)
					return
				}
				var cmd terminal.Command
				decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024))
				if decoder.Decode(&cmd) != nil {
					http.Error(w, "请求格式无效", 400)
					return
				}
				var extra any
				if err := decoder.Decode(&extra); err != io.EOF {
					http.Error(w, "请求格式无效", 400)
					return
				}
				result, err := app.Terminal(cmd)
				if err != nil {
					w.WriteHeader(400)
					json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
				} else {
					json.NewEncoder(w).Encode(result)
				}
			case "/api/events":
				w.Header().Set("Content-Type", "text/event-stream")
				w.Header().Set("Connection", "keep-alive")
				f, ok := w.(http.Flusher)
				if !ok {
					return
				}
				channel := make(chan []byte, 1)
				app.hubMu.Lock()
				app.subscribers[channel] = true
				app.hubMu.Unlock()
				defer func() { app.hubMu.Lock(); delete(app.subscribers, channel); app.hubMu.Unlock() }()
				app.changed()
				ticker := time.NewTicker(10 * time.Second)
				defer ticker.Stop()
				for {
					select {
					case <-r.Context().Done():
						return
					case raw := <-channel:
						fmt.Fprintf(w, "data: %s\n\n", raw)
						f.Flush()
					case <-ticker.C:
						fmt.Fprint(w, ": keepalive\n\n")
						f.Flush()
					}
				}
			default:
				http.NotFound(w, r)
			}
			return
		}
		fileServer.ServeHTTP(w, r)
	})}
	go c.server.Serve(listener)
	return c, nil
}
func (c *Control) Close() {
	ctx, cn := context.WithTimeout(context.Background(), time.Second)
	defer cn()
	c.server.Shutdown(ctx)
}
