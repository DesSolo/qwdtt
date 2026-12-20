package main

import (
	"bytes"
	"encoding/json"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestAdminPanel(t *testing.T) {
	oldDB, oldFile, oldKeys := db, dbFile, serverWrapKeys
	defer func() { db, dbFile, serverWrapKeys = oldDB, oldFile, oldKeys; setAdminAPIToken("") }()
	dir := t.TempDir()
	serverWrapKeys = newWrapKeyStore()
	initDB(dir, "owner", "", "")
	const token = "test-panel-secret"
	setAdminAPIToken(token)
	srv := httptest.NewTLSServer(adminHandler())
	defer srv.Close()
	request := func(path string, form url.Values, authorized bool, status int) []byte {
		t.Helper()
		method := "GET"
		if form != nil {
			method = "POST"
		}
		req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if authorized {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != status || resp.Header.Get("Cache-Control") != "no-store" || bytes.Contains(body, []byte(token)) {
			t.Fatalf("%s status %d, err %v", path, resp.StatusCode, err)
		}
		return body
	}
	for _, path := range []string{"/", "/panel.js", "/panel.css"} {
		if len(request(path, nil, false, 200)) == 0 {
			t.Fatal(path)
		}
	}
	const base = "/admin/passwords"
	request(base, nil, false, 401)
	request("/admin/profile", url.Values{}, false, 401)
	create := func(name string) string {
		var view adminPasswordView
		if err := json.Unmarshal(request(base, url.Values{"label": {name}, "days": {"7"}}, true, 200), &view); err != nil || view.MaxDevices != 1 || view.Password == "" {
			t.Fatal("invalid access", err)
		}
		return view.Password
	}
	a, b := create("Анна & Ко"), create("Борис")
	profile := url.Values{"password": {a}, "host": {"vpn.example.org"}}
	var result struct {
		Link string
		QR   []byte
	}
	if err := json.Unmarshal(request("/admin/profile", profile, true, 200), &result); err != nil {
		t.Fatal(err)
	}
	if result.Link != buildQwdttLink("Анна & Ко", "vpn.example.org", "", a) {
		t.Fatal("wrong profile")
	}
	if _, err := png.Decode(bytes.NewReader(result.QR)); err != nil {
		t.Fatal(err)
	}
	request(base+"/update", url.Values{"password": {a}, "days": {"60"}}, true, 200)
	if db.Passwords[a].ExpiresAt < time.Now().Add(59*24*time.Hour).Unix() {
		t.Fatal("expiry")
	}
	for _, p := range []string{a, b} {
		db.Passwords[p].canConnectAndBind(p)
		db.Devices[p] = &ClientDevice{DeviceID: p}
		setDeviceOwner(db.Devices[p], p)
	}
	connect := func(p string) (net.Conn, net.Conn) {
		client, server := net.Pipe()
		t.Cleanup(func() { client.Close() })
		t.Cleanup(func() { server.Close() })
		t.Cleanup(trackCredentialConnection(p, p, server))
		return client, server
	}
	first, _ := connect(a)
	second, peer := connect(b)
	params := url.Values{"password": {a}}
	request(base+"/deactivate", params, true, 200)
	request("/admin/profile", profile, true, 404)
	first.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := first.Read(make([]byte, 1)); err != io.EOF {
		t.Fatal("first connection still open", err)
	}
	if err := second.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal("second disconnected", err)
	}
	go peer.Write([]byte("ok"))
	buf := make([]byte, 2)
	if _, err := io.ReadFull(second, buf); err != nil || string(buf) != "ok" {
		t.Fatal("second connection lost traffic", err)
	}
	serverWrapKeys = newWrapKeyStore()
	initDB(dir, "owner", "", "")
	check := func(pass string, allowed bool) {
		key, _ := deriveWrapKey(pass)
		cfg, _ := NewObfsConfig("audio")
		st, _ := NewObfsState()
		packet, err := obfsWrapPacket(key, []byte("test"), cfg, st, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, _, _, err = serverWrapKeys.Unwrap(packet, make([]byte, 2048))
		if (err == nil) != allowed || persistedPeerAllowed(pass, db.Devices[pass]) != allowed {
			t.Fatal("incorrect access after restart")
		}
	}
	check(a, false)
	check(b, true)
	request(base+"/activate", params, true, 200)
	check(a, true)
	request(base+"/unbind-device", url.Values{"password": {a}, "device_id": {a}}, true, 200)
	if db.Devices[a] != nil || len(db.Passwords[a].DeviceIDs) > 0 {
		t.Fatal("still bound")
	}
	request(base+"/delete", params, true, 200)
	if db.Passwords[a] != nil {
		t.Fatal("not deleted")
	}
	for i := 1; i < maxGeneratedPasswords; i++ {
		create("test")
	}
	request(base, url.Values{}, true, 409)
}
