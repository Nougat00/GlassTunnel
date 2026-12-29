package main

import (
	"context"
	_ "embed"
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

//go:embed upload.html
var uploadHTML string

var form = template.Must(template.New("form").Parse(uploadHTML))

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
