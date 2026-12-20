package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/DesSolo/qwdtt/server/internal/access"
	"github.com/DesSolo/qwdtt/server/internal/adminauth"
)

func (a *api) registerAdminAPIRoutes(mux *http.ServeMux, token string) {
	guard := adminauth.New(token)
	register := func(path string, get, post http.HandlerFunc) {
		methods := "POST"
		if get != nil {
			methods = "GET, POST"
		}
		mux.HandleFunc("/admin/"+path, func(w http.ResponseWriter, r *http.Request) {
			setAdminCORSHeaders(w, methods)
			if r.Method == http.MethodOptions {
				return
			}
			handler := post
			if r.Method == http.MethodGet {
				handler = get
			} else if r.Method != http.MethodPost {
				handler = nil
			}
			if handler == nil {
				w.Header().Set("Allow", methods+", OPTIONS")
				writeAdminError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			if !guard.Authorized(r) {
				writeAdminError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			if r.Method == http.MethodPost {
				if err := r.ParseMultipartForm(64 << 10); err != nil && !errors.Is(err, http.ErrNotMultipart) {
					writeAdminError(w, http.StatusBadRequest, "invalid form data")
					return
				}
			}
			handler(w, r)
		})
	}
	register("profile", nil, a.handleAdminProfile)
	register("passwords", a.handleAdminListPasswords, a.handleAdminCreatePassword)
	register("passwords/update", nil, a.handleAdminUpdatePassword)
	register("passwords/activate", nil, a.adminChange(a.svc.Activate))
	register("passwords/deactivate", nil, a.adminChange(a.svc.Deactivate))
	register("passwords/delete", nil, a.handleAdminDeletePassword)
	register("passwords/unbind-device", nil, a.handleAdminUnbindDevice)
}

func writeAdminJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeAdminError(w http.ResponseWriter, status int, msg string) {
	writeAdminJSON(w, status, map[string]string{"error": msg})
}

func setAdminCORSHeaders(w http.ResponseWriter, methods string) {
	w.Header().Set("Access-Control-Allow-Methods", methods+", OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
	w.Header().Set("Cache-Control", "no-store")
}

type adminPasswordView struct {
	LastActivity  int64    `json:"last_activity"`
	DownBps       float64  `json:"down_bytes_per_second"`
	UpBps         float64  `json:"up_bytes_per_second"`
	Password      string   `json:"password"`
	Label         string   `json:"label"`
	VkHash        string   `json:"vk_hash"`
	Ports         string   `json:"ports"`
	MaxDevices    int      `json:"max_devices"`
	DeviceIDs     []string `json:"device_ids"`
	ExpiresAt     int64    `json:"expires_at"`
	IsDeactivated bool     `json:"is_deactivated"`
	DownBytes     int64    `json:"down_bytes"`
	UpBytes       int64    `json:"up_bytes"`
	ActiveDevices int      `json:"active_devices"`
	// Для ссылок qwdtt://, которые приложение собирает само (см. bot_links.go).
	// Старые версии приложения эти поля игнорируют.
	DiagKey    string `json:"diag_key,omitempty"`
	RawPort    int    `json:"raw_port,omitempty"`
	DirectPort int    `json:"direct_port,omitempty"`
}

func (a *api) toAdminPasswordView(pass string, entry *access.Entry) adminPasswordView {
	ids := entry.BoundIDs()
	return adminPasswordView{
		LastActivity:  entry.LastActivity,
		DownBps:       entry.DownBps,
		UpBps:         entry.UpBps,
		Password:      pass,
		Label:         entry.Label,
		VkHash:        entry.VkHash,
		Ports:         entry.Ports,
		MaxDevices:    max(1, entry.MaxDevices),
		DeviceIDs:     append([]string(nil), ids...),
		ExpiresAt:     entry.ExpiresAt,
		IsDeactivated: entry.IsDeactivated,
		DownBytes:     entry.DownBytes,
		UpBytes:       entry.UpBytes,
		ActiveDevices: a.svc.Active(ids),
		DiagKey:       a.diag.Token(),
		RawPort:       a.diag.Port("raw"),
		DirectPort:    a.diag.Port("direct"),
	}
}

func (a *api) handleAdminListPasswords(w http.ResponseWriter, _ *http.Request) {
	entries := a.svc.List()
	views := make([]adminPasswordView, 0, len(entries))
	for pass, entry := range entries {
		if entry == nil {
			continue
		}
		views = append(views, a.toAdminPasswordView(pass, entry))
	}

	writeAdminJSON(w, http.StatusOK, map[string]any{"passwords": views, "limit": access.Limit})
}

func writeAccessError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, access.ErrLimit):
		writeAdminError(w, http.StatusConflict, err.Error())
	case errors.Is(err, access.ErrMissing):
		writeAdminError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, access.ErrSave):
		writeAdminError(w, http.StatusInternalServerError, access.ErrSave.Error())
	default:
		writeAdminError(w, http.StatusInternalServerError, "password operation failed")
	}
}

// Zero means the field was omitted. Creation supplies defaults, updates leave it unchanged.
func accessLimits(r *http.Request, create bool) (days, devices int, err error) {
	if create {
		days, devices = 30, 1
	}
	if v := r.Form.Get("days"); v != "" || !create && r.Form.Has("days") {
		days, err = strconv.Atoi(v)
		if err != nil || days < 1 || days > 365 {
			return 0, 0, errors.New("days must be between 1 and 365")
		}
	}
	if v := r.Form.Get("max_devices"); v != "" || !create && r.Form.Has("max_devices") {
		devices, err = strconv.Atoi(v)
		if err != nil || devices < 1 {
			return 0, 0, errors.New("max_devices must be a positive number")
		}
	}
	return days, devices, nil
}

func (a *api) handleAdminCreatePassword(w http.ResponseWriter, r *http.Request) {
	days, devices, err := accessLimits(r, true)
	if err != nil {
		writeAdminError(w, http.StatusBadRequest, err.Error())
		return
	}
	pass, entry, err := a.svc.Create(access.Entry{
		Label: r.Form.Get("label"), VkHash: r.Form.Get("vk_hash"), Ports: r.Form.Get("ports"),
		MaxDevices: devices, ExpiresAt: access.ExpiresIn(days),
	})
	if err != nil {
		writeAccessError(w, err)
		return
	}
	writeAdminJSON(w, http.StatusOK, a.toAdminPasswordView(pass, &entry))
}

func (a *api) adminChange(change access.Change) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		pass := r.Form.Get("password")
		if pass == "" {
			writeAdminError(w, http.StatusBadRequest, "password is required")
			return
		}
		entry, err := change(pass)
		if err != nil {
			writeAccessError(w, err)
			return
		}
		writeAdminJSON(w, http.StatusOK, a.toAdminPasswordView(pass, &entry))
	}
}

func (a *api) handleAdminUpdatePassword(w http.ResponseWriter, r *http.Request) {
	days, devices, err := accessLimits(r, false)
	if err != nil {
		writeAdminError(w, http.StatusBadRequest, err.Error())
		return
	}
	patch := access.Update{Days: days, MaxDevices: devices}
	if r.Form.Has("label") {
		label := r.Form.Get("label")
		patch.Label = &label
	}
	if r.Form.Has("vk_hash") {
		hash := r.Form.Get("vk_hash")
		patch.VKHash = &hash
	}
	a.adminChange(func(pass string) (access.Entry, error) { return a.svc.Update(pass, patch) })(w, r)
}

func (a *api) handleAdminUnbindDevice(w http.ResponseWriter, r *http.Request) {
	id := r.Form.Get("device_id")
	if id == "" {
		writeAdminError(w, http.StatusBadRequest, "device_id is required")
		return
	}
	a.adminChange(a.svc.Unbind(id))(w, r)
}

func (a *api) handleAdminDeletePassword(w http.ResponseWriter, r *http.Request) {
	pass := r.Form.Get("password")
	if pass == "" {
		writeAdminError(w, http.StatusBadRequest, "password is required")
		return
	}
	if _, err := a.svc.Delete(pass); err != nil {
		writeAccessError(w, err)
		return
	}
	writeAdminJSON(w, http.StatusOK, map[string]bool{"success": true})
}
