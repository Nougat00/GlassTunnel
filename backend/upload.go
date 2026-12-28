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
<style>:root{color-scheme:dark}body{font:18px/1.5 system-ui,sans-serif;background:#0b0f14;color:#eef3f7;max-width:32em;margin:8vh auto;padding:24px}h1{font-weight:500}label{display:block;margin:1.6em 0 .4em}input,button{font:inherit;color:inherit}input[type=text]{width:100%;box-sizing:border-box;background:#151c24;border:1px solid #33404d;border-radius:8px;padding:.6em}small{color:#a8b5c1}button{margin-top:2em;background:#8fd3ff;color:#06141f;border:0;border-radius:999px;padding:.7em 1.6em}.bad{color:#ffb4a8}</style>
<h1>{{call .T "Add a VPN profile"}}</h1>{{range .Errors}}<p class="bad" role="alert">{{.}}</p>{{end}}{{if .Added}}<p role="status">{{call .T "Added"}}: {{.Added}}</p>{{end}}{{if not .Done}}
<form method="post" enctype="multipart/form-data"><label for="f">{{call .T "Choose WireGuard or AmneziaWG .conf files."}}</label><input id="f" type="file" name="profile" accept=".conf" multiple required>
<label for="n">{{call .T "Only these networks"}}</label><input id="n" type="text" name="networks" value="{{.Networks}}" autocomplete="off" autocapitalize="off" spellcheck="false"><small>{{call .T "Only traffic to these addresses uses the VPN, such as 192.168.50.0/24 for a home network or 192.168.50.10 for one server. Leave it empty to follow the profile."}}</small><br>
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
