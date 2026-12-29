package main

import (
	"context"
	"fmt"
	"glasstunnel/profile"
	"html/template"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var form = template.Must(template.New("form").Parse(`<!doctype html><html lang="{{.Lang}}" dir="{{.Dir}}"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>GlassTunnel</title>
<meta name="theme-color" content="#000000">
<style>*{box-sizing:border-box;margin:0;padding:0}html{background:#000;color:#fff;color-scheme:dark}body{font:16px/1.5 -apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,sans-serif;padding:max(12vh,env(safe-area-inset-top)) 22px 40px;max-width:420px;margin:0 auto}
.mark{display:block;height:34px;margin:0 0 22px}h1{font-weight:400;font-size:26px;line-height:1.2;margin:0 0 8px}p{margin-top:16px;overflow-wrap:anywhere}label{display:block;font-size:14px;color:rgba(255,255,255,.7);margin:22px 0 6px}
input{width:100%;font:inherit;color:#fff;background:rgba(255,255,255,.08);border:1px solid rgba(255,255,255,.4);border-radius:8px;padding:12px 14px}input:focus{outline:none;border-color:#1ec15f}input::file-selector-button{font:inherit;color:#fff;background:rgba(255,255,255,.14);border:0;border-radius:6px;padding:6px 12px;margin-inline-end:12px}
small{display:block;font-size:14px;color:rgba(255,255,255,.65);margin-top:8px}button{width:100%;margin-top:24px;font:inherit;font-weight:500;color:#000;background:#1ec15f;border:0;border-radius:8px;padding:14px;cursor:pointer}button:focus-visible{outline:2px solid #fff;outline-offset:2px}.bad{color:#ff8a80}.done{color:#1ec15f}</style>
<svg class="mark" viewBox="124 102 264 294" role="img" aria-label="GlassTunnel"><path d="M144 376V210L256 122L368 210V376M218 376V290a38 38 0 0 1 76 0V376" fill="none" stroke="currentColor" stroke-width="40" stroke-linecap="round" stroke-linejoin="round"/></svg>
<h1>{{call .T "Add a VPN profile"}}</h1>{{range .Errors}}<p class="bad" role="alert">{{.}}</p>{{end}}{{if .Added}}<p class="done" role="status">{{call .T "Added"}}: {{.Added}}</p>{{end}}{{if not .Done}}
<form method="post" enctype="multipart/form-data"><label for="f">{{call .T "Choose WireGuard or AmneziaWG .conf files."}}</label><input id="f" type="file" name="profile" accept=".conf" multiple required>
<label for="n">{{call .T "Only these networks"}}</label><input id="n" type="text" name="networks" value="{{.Networks}}" autocomplete="off" autocapitalize="off" spellcheck="false"><small>{{call .T "Only traffic to these addresses uses the VPN, such as 192.168.50.0/24 for a home network or 192.168.50.10 for one server. Leave it empty to follow the profile."}}</small>
<button>{{call .T "Upload"}}</button></form>{{end}}</html>`))

// maxFiles is about how many profiles one upload may hold.
const maxFiles = 20

// page is a one-time upload page, for adding a profile from the TV app.
type page struct {
	key, url string
	server   *http.Server
}

func openUpload(add func(name, conf, networks string) error, done func(key string)) (*page, error) {
	host := ""
	for _, n := range localNetworks() {
		if n.IP.To4() != nil && n.IP.IsGlobalUnicast() {
			host = n.IP.String()
			break
		}
	}
	if host == "" {
		return nil, profile.Fail{Key: noNetwork}
	}
	l, e := net.Listen("tcp4", host+":0")
	if e != nil {
		return nil, e
	}
	key := token(5)
	p := &page{key: key, url: fmt.Sprintf("http://%s/%s/", l.Addr(), key)}
	var mutex sync.Mutex
	used := false
	p.server = &http.Server{ReadTimeout: 20 * time.Second, WriteTimeout: 20 * time.Second, ReadHeaderTimeout: 5 * time.Second}
	p.server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mutex.Lock()
		defer mutex.Unlock()
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if used || r.URL.Path != "/"+key+"/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		say := speak(r.Header.Get("Accept-Language"))
		show := func(code int, added, errors []string, networks string) {
			w.WriteHeader(code)
			form.Execute(w, map[string]interface{}{"T": say.T, "Lang": say.Lang, "Dir": say.Dir(),
				"Errors": errors, "Added": strings.Join(added, ", "), "Networks": networks, "Done": len(added) > 0 && len(errors) == 0})
		}
		if r.Method == "GET" {
			show(200, nil, nil, "")
			return
		}
		if r.Method != "POST" {
			w.WriteHeader(405)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxFiles*maxConf+56<<10)
		if e := r.ParseMultipartForm(maxFiles * maxConf); e != nil || len(r.MultipartForm.File["profile"]) == 0 {
			show(400, nil, []string{say.why(badFile)}, "")
			return
		}
		// What is wrong with one file does not keep the others out.
		networks := r.FormValue("networks")
		var added, errors []string
		for _, h := range r.MultipartForm.File["profile"] {
			name := strings.TrimSuffix(filepath.Base(h.Filename), filepath.Ext(h.Filename))
			if e := addFile(h, name, networks, add); e != nil {
				errors = append(errors, h.Filename+": "+say.why(e))
			} else {
				added = append(added, name)
			}
		}
		if len(errors) > 0 {
			show(400, added, errors, networks)
			return
		}
		used = true
		show(200, added, nil, "")
		done(key)
	})
	go p.server.Serve(l)
	return p, nil
}

func addFile(h *multipart.FileHeader, name, networks string, add func(name, conf, networks string) error) error {
	if !strings.HasSuffix(strings.ToLower(h.Filename), ".conf") || h.Size > maxConf {
		return badFile
	}
	f, e := h.Open()
	if e != nil {
		return e
	}
	defer f.Close()
	b, e := io.ReadAll(f)
	if e != nil {
		return e
	}
	return add(name, string(b), networks)
}

// close lets the page being sent finish.
func (p *page) close() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p.server.Shutdown(ctx)
}
