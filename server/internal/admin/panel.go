package admin

import (
	"embed"
	"net"
	"net/http"
	"regexp"
	"strings"

	"github.com/DesSolo/qwdtt/server/internal/access"
	"github.com/DesSolo/qwdtt/server/internal/diagnostics"
	"github.com/DesSolo/qwdtt/server/internal/profile"

	"github.com/skip2/go-qrcode"
)

//go:embed panel/*
var panelFiles embed.FS

type api struct {
	svc  *access.Service
	diag *diagnostics.State
}

func Handler(token string, svc *access.Service, diag *diagnostics.State) http.Handler {
	a := &api{svc: svc, diag: diag}
	mux := http.NewServeMux()
	a.registerAdminAPIRoutes(mux, token)
	for route, file := range map[string]string{"/{$}": "index.html", "/panel.css": "panel.css", "/panel.js": "panel.js"} {
		mux.HandleFunc("GET "+route, func(w http.ResponseWriter, r *http.Request) {
			http.ServeFileFS(w, r, panelFiles, "panel/"+file)
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		mux.ServeHTTP(w, r)
	})
}

var hostLabel = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

func validProfileHost(host string) bool {
	if ip := net.ParseIP(host); ip != nil {
		return !ip.IsUnspecified()
	}
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if !hostLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func (a *api) handleAdminProfile(w http.ResponseWriter, r *http.Request) {
	host := strings.TrimSpace(r.PostFormValue("host"))
	if !validProfileHost(host) {
		writeAdminError(w, http.StatusBadRequest, "invalid host")
		return
	}
	pass := r.PostFormValue("password")
	entry, _ := a.svc.Lookup(pass)
	if entry == nil || entry.IsDeactivated || access.Expired(entry) {
		writeAdminError(w, http.StatusNotFound, "access unavailable")
		return
	}
	link := profile.Link(a.diag, entry.Label, host, entry.VkHash, pass)

	png, err := qrcode.Encode(link, qrcode.Medium, 512)
	if err != nil {
		writeAdminError(w, http.StatusUnprocessableEntity, "profile too long")
		return
	}
	writeAdminJSON(w, http.StatusOK, map[string]any{"link": link, "qr": png})
}
