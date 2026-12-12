package dashboard

import (
	"embed"
	"encoding/json"
	"errors"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"strconv"
)

//go:embed shell
var shellFS embed.FS

var modulesTmpl = template.Must(template.ParseFS(shellFS, "shell/modules.html"))

type navItem struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Base      string `json:"base"`
	FullBleed bool   `json:"full_bleed"`
}

func (l *Launcher) shellRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok"))
	})
	sub, err := fs.Sub(shellFS, "shell")
	if err != nil {
		panic(err)
	}
	static := http.StripPrefix("/_shell/", http.FileServerFS(sub))
	mux.HandleFunc("GET /_shell/nav.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		static.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /_shell/nav.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		static.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /_shell/nav.json", l.handleNav)
	mux.HandleFunc("POST /_shell/modules/{id}/shown", l.handleShown)
	mux.HandleFunc("GET /modules", l.handleModules)
}

func (l *Launcher) handleNav(w http.ResponseWriter, _ *http.Request) {
	items := []navItem{{ID: "home", Title: "Home", Base: "/"}}
	for _, s := range l.Statuses() {
		if !s.Mounted || !s.Shown {
			continue
		}
		fb := false
		for _, m := range l.modules {
			if m.ID() == s.ID {
				fb = m.FullBleed()
			}
		}
		items = append(items, navItem{ID: s.ID, Title: s.Title, Base: s.Base, FullBleed: fb})
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(items)
}

func (l *Launcher) handleShown(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	shown, err := strconv.ParseBool(r.PostForm.Get("shown"))
	if err != nil {
		http.Error(w, "shown must be true or false", http.StatusBadRequest)
		return
	}
	if err := l.cfg.SetShown(l.cfgPath, id, shown); err != nil {
		if errors.Is(err, ErrUnknownModule) {
			http.Error(w, "unknown module", http.StatusNotFound)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (l *Launcher) handleModules(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	type row struct {
		Status
		MS int64
	}
	rows := []row{}
	for _, s := range l.Statuses() {
		rows = append(rows, row{Status: s, MS: s.MountTook.Milliseconds()})
	}
	if err := modulesTmpl.Execute(w, rows); err != nil {
		log.Printf("dashboard: render /modules: %v", err)
	}
}
