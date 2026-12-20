// Package adminauth checks bearer tokens and throttles failed attempts per IP.
package adminauth

import (
	"crypto/sha256"
	"crypto/subtle"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

type attempt struct {
	count                    int
	windowStart, blockedTill time.Time
}

type Guard struct {
	hash     [sha256.Size]byte
	enabled  bool
	mu       sync.Mutex
	attempts map[string]attempt
}

func New(token string) *Guard {
	return &Guard{hash: sha256.Sum256([]byte(token)), enabled: token != "", attempts: make(map[string]attempt)}
}

func (g *Guard) Authorized(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	hash := sha256.Sum256([]byte(strings.TrimSpace(token)))
	valid := g.enabled && bearer && subtle.ConstantTimeCompare(hash[:], g.hash[:]) == 1
	return g.record(host, valid, time.Now())
}

func (g *Guard) record(host string, valid bool, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	a := g.attempts[host]
	if now.Before(a.blockedTill) {
		return false
	}
	if valid {
		delete(g.attempts, host)
		return true
	}
	for address, existing := range g.attempts {
		if now.Sub(existing.windowStart) > 10*time.Minute && now.After(existing.blockedTill) {
			delete(g.attempts, address)
		}
	}
	if a.windowStart.IsZero() || now.Sub(a.windowStart) > time.Minute {
		a = attempt{windowStart: now}
	}
	a.count++
	if a.count >= 5 {
		a.blockedTill = now.Add(5 * time.Minute)
	}
	g.attempts[host] = a
	return false
}
