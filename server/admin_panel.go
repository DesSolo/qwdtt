package main

import (
	"embed"
	"net"
	"net/http"
	"regexp"
	"strings"

	"github.com/skip2/go-qrcode"
)

//go:embed panel/*
var panelFiles embed.FS

func adminHandler() http.Handler {
	mux := http.NewServeMux()
	registerAdminAPIRoutes(mux)
	mux.HandleFunc("POST /admin/profile", handleAdminProfile)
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

func handleAdminProfile(w http.ResponseWriter, r *http.Request) {
	if !adminAuthorized(r) {
		writeAdminError(w, 401, "unauthorized")
		return
	}
	host := strings.TrimSpace(r.PostFormValue("host"))
	if !validProfileHost(host) {
		writeAdminError(w, 400, "invalid host")
		return
	}
	pass := r.PostFormValue("password")
	dbMutex.Lock()
	entry := db.Passwords[pass]
	if entry == nil || entry.IsDeactivated || isPasswordExpired(entry) {
		dbMutex.Unlock()
		writeAdminError(w, 404, "access unavailable")
		return
	}
	link := buildQwdttLink(entry.Label, host, entry.VkHash, pass)
	dbMutex.Unlock()
	png, err := qrcode.Encode(link, qrcode.Medium, 512)
	if err != nil {
		writeAdminError(w, 422, "profile too long")
		return
	}
	writeAdminJSON(w, 200, map[string]any{"link": link, "qr": png})
}
