package main

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConnectionProfile(t *testing.T) {
	for _, tc := range []struct {
		link, peer, pass, hashes, listen, workers, auth, diag string
	}{
		{"qwdtt://config?peer=example.org%3A1234&hashes=a%2Cb&pass=a%2Bb%26c%3D&port=9012&workers=27&dk=token", "example.org:1234", "a+b&c=", "a,b", "127.0.0.1:9012", "27", "", "token"},
		{"wdtt://192.0.2.1:56000:56001:9001:test:https://vk.com/call/join/abc", "192.0.2.1:56000", "test", "https://vk.com/call/join/abc", "127.0.0.1:9001", "9", "", ""},
		{"qwdtt:config?peer=example.org&dtls_port=1234&pass=test", "example.org:1234", "test", "", "127.0.0.1:9000", "18", "teams", ""},
	} {
		got, err := profileFlags(tc.link)
		if err != nil {
			t.Fatal(err)
		}
		for key, want := range map[string]string{"peer": tc.peer, "password": tc.pass, "vk": tc.hashes, "listen": tc.listen, "n": tc.workers, "vk-auth": tc.auth, "diag-key": tc.diag} {
			if got[key] != want {
				t.Errorf("%s = %q, want %q", key, got[key], want)
			}
		}
	}
}

func TestProfileErrorsDoNotRevealSecrets(t *testing.T) {
	if err := loadConnectionProfile(flag.NewFlagSet("client", flag.ContinueOnError), "qwdtt://config?peer=host&pass=secret"); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("profile path error: %v", err)
	}
	for _, link := range []string{"wdtt://secret", "qwdtt://config?pass=secret", "qwdtt://config?peer=host&pass=secret%ZZ", "qwdtt://config?peer=host:0&pass=secret", "qwdtt://config?peer=host&pass=secret&port=65536", "qwdtt://config?peer=host&pass=secret&workers=-1"} {
		if _, err := profileFlags(link); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("unexpected profile error: %v", err)
		}
	}
}

func TestProfileFlagOverrides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "client.qwdtt")
	if err := os.WriteFile(path, []byte("qwdtt://config?peer=host&pass=test&port=9123\n"), 0600); err != nil {
		t.Fatal(err)
	}
	fs := flag.NewFlagSet("client", flag.ContinueOnError)
	for _, key := range []string{"peer", "password", "vk", "vk-auth", "listen", "device-id", "diag-key"} {
		fs.String(key, "", "")
	}
	n := fs.Int("n", 9, "")
	if err := fs.Parse([]string{"-n", "1", "-listen", "127.0.0.1:19000", "-device-id", "custom"}); err != nil {
		t.Fatal(err)
	}
	if err := loadConnectionProfile(fs, path); err != nil {
		t.Fatal(err)
	}
	if *n != 1 || fs.Lookup("listen").Value.String() != "127.0.0.1:19000" || fs.Lookup("device-id").Value.String() != "custom" || fs.Lookup("peer").Value.String() != "host:56000" {
		t.Fatal("profile overrides are incorrect")
	}
}

func TestExportWG(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wg.conf")
	if err := exportWG(path, "first"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatal(info.Mode())
	}
	if err := os.Symlink(path, path+".link"); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{path, path + ".link"} {
		if err := exportWG(target, "second"); !errors.Is(err, os.ErrExist) {
			t.Fatalf("overwrite: %v", err)
		}
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "first\n" {
		t.Fatal("original export changed")
	}
}
