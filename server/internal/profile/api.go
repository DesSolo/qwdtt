package profile

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"

	"github.com/DesSolo/qwdtt/server/internal/access"

	"net"
	"net/http"
	"sync"
	"time"
)

// ==================== HTTP Control API ====================

type challengeAttempt struct {
	count       int
	windowStart time.Time
}

type api struct {
	svc *access.Service
	sync.Mutex
	items    map[string]time.Time
	attempts map[string]challengeAttempt
}

func (a *api) handleAPIProfileChallenge(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	now := time.Now()
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	a.Lock()
	for address, attempt := range a.attempts {
		if now.Sub(attempt.windowStart) > time.Minute {
			delete(a.attempts, address)
		}
	}
	attempt := a.attempts[host]
	if attempt.windowStart.IsZero() || now.Sub(attempt.windowStart) > time.Minute {
		attempt = challengeAttempt{windowStart: now}
	}
	if attempt.count >= 30 {
		a.Unlock()
		http.Error(w, `{"error":"Too many requests"}`, http.StatusTooManyRequests)
		return
	}
	attempt.count++
	a.attempts[host] = attempt
	for value, expires := range a.items {
		if !expires.After(now) {
			delete(a.items, value)
		}
	}
	if len(a.items) >= 8192 {
		a.Unlock()
		http.Error(w, `{"error":"Too many requests"}`, http.StatusTooManyRequests)
		return
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		a.Unlock()
		http.Error(w, `{"error":"Internal error"}`, http.StatusInternalServerError)
		return
	}
	nonce := base64.RawURLEncoding.EncodeToString(b)
	a.items[nonce] = now.Add(time.Minute)
	a.Unlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"nonce": nonce})
}

func profileKeyID(password string) string {
	sum := sha256.Sum256([]byte("WDTT-PROFILE-ID-v1\x00" + password))
	return hex.EncodeToString(sum[:])
}

func (a *api) authenticateProfileRequest(r *http.Request, action string) (string, string, bool) {
	deviceID := r.FormValue("device_id")
	nonce := r.FormValue("nonce")
	keyID := r.FormValue("key_id")
	proof, err := hex.DecodeString(r.FormValue("proof"))
	if deviceID == "" || nonce == "" || keyID == "" || err != nil || len(proof) != sha256.Size {
		return "", "", false
	}
	now := time.Now()
	a.Lock()
	expires, exists := a.items[nonce]
	a.Unlock()
	if !exists || !expires.After(now) {
		return "", "", false
	}
	for password, entry := range a.svc.List() {
		candidateKeyID := profileKeyID(password)
		if subtle.ConstantTimeCompare([]byte(candidateKeyID), []byte(keyID)) != 1 || access.Expired(entry) || entry.IsDeactivated {
			continue
		}
		mac := hmac.New(sha256.New, []byte(password))
		mac.Write([]byte(action + "\n" + deviceID + "\n" + nonce))
		if hmac.Equal(proof, mac.Sum(nil)) {
			a.Lock()
			currentExpiry, stillExists := a.items[nonce]
			if stillExists && currentExpiry.After(time.Now()) {
				delete(a.items, nonce)
			}
			a.Unlock()
			if !stillExists || !currentExpiry.After(time.Now()) {
				return "", "", false
			}
			return password, deviceID, true
		}
		return "", "", false
	}
	return "", "", false
}

func (a *api) handleAPIProfileStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	password, deviceID, valid := a.authenticateProfileRequest(r, "status")
	if !valid {
		http.Error(w, `{"error":"Unauthorized"}`, http.StatusUnauthorized)
		return
	}
	entry, _ := a.svc.Lookup(password)
	if access.Expired(entry) || entry.IsDeactivated {
		http.Error(w, `{"error":"Unauthorized"}`, http.StatusUnauthorized)
		return
	}
	ids := entry.BoundIDs()
	resp := map[string]any{
		"max_devices":      max(1, entry.MaxDevices),
		"bound_devices":    len(ids),
		"active_devices":   a.svc.Active(ids),
		"is_current_bound": access.HasDevice(entry, deviceID),
		"expires_at":       entry.ExpiresAt,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

func (a *api) handleAPIProfileUnbind(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	password, deviceID, valid := a.authenticateProfileRequest(r, "unbind")
	if !valid {
		http.Error(w, `{"error":"Unauthorized"}`, http.StatusUnauthorized)
		return
	}
	err := a.svc.UnbindActive(password, deviceID)
	if err == access.ErrMissing {
		http.Error(w, `{"error":"Unauthorized"}`, http.StatusUnauthorized)
		return
	}
	if err != nil {
		http.Error(w, `{"error":"Internal error"}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte(`{"success":true}`))
}

func Handler(svc *access.Service) http.Handler {
	a := &api{svc: svc, items: make(map[string]time.Time), attempts: make(map[string]challengeAttempt)}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/profile/challenge", a.handleAPIProfileChallenge)
	mux.HandleFunc("/api/profile/status", a.handleAPIProfileStatus)
	mux.HandleFunc("/api/profile/unbind", a.handleAPIProfileUnbind)
	return mux
}
