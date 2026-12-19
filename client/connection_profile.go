package main

import (
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
)

var errProfile = errors.New("некорректный профиль qwdtt://config или wdtt://")

// Never wrap URL parsing errors: they can include the entire password.
func profileFlags(raw string) (map[string]string, error) {
	raw = strings.TrimSpace(raw)
	var q url.Values
	switch {
	case strings.HasPrefix(raw, "wdtt://"):
		parts := strings.SplitN(strings.TrimPrefix(raw, "wdtt://"), ":", 6)
		if len(parts) != 6 {
			return nil, errProfile
		}
		q = url.Values{
			"peer":    {net.JoinHostPort(parts[0], parts[1])},
			"port":    {parts[3]},
			"pass":    {parts[4]},
			"hashes":  {parts[5]},
			"workers": {"9"},
		}
	case strings.HasPrefix(raw, "qwdtt://config?"), strings.HasPrefix(raw, "qwdtt:config?"):
		_, query, _ := strings.Cut(raw, "?")
		query, _, _ = strings.Cut(query, "#")
		var err error
		q, err = url.ParseQuery(query)
		if err != nil {
			return nil, errProfile
		}
	default:
		return nil, errProfile
	}
	peer := strings.TrimSpace(q.Get("peer"))
	if peer == "" || strings.ContainsAny(peer, " /?#@|\r\n\t") || q.Get("pass") == "" || strings.ContainsAny(q.Get("pass"), "|\r\n") {
		return nil, errProfile
	}
	host, port, err := net.SplitHostPort(peer)
	if err != nil {
		host = strings.Trim(peer, "[]")
		if strings.Contains(host, ":") && net.ParseIP(host) == nil {
			return nil, errProfile
		}
		port = q.Get("dtls_port")
		if port == "" {
			port = q.Get("server_port")
		}
		if port == "" {
			port = "56000"
		}
	}
	local := q.Get("port")
	if local == "" {
		local = "9000"
	}
	workers := q.Get("workers")
	if workers == "" {
		workers = "18"
	}
	if host == "" {
		return nil, errProfile
	}
	for _, v := range []struct {
		value string
		max   int
	}{{port, 65535}, {local, 65535}, {workers, 162}} {
		n, err := strconv.Atoi(v.value)
		if err != nil || n < 1 || n > v.max {
			return nil, errProfile
		}
	}
	opts := map[string]string{
		"peer":     net.JoinHostPort(host, port),
		"password": q.Get("pass"),
		"vk":       q.Get("hashes"),
		"diag-key": q.Get("dk"),
		"listen":   "127.0.0.1:" + local,
		"n":        workers,
	}
	if opts["vk"] == "" {
		opts["vk-auth"] = "teams"
	}
	return opts, nil
}

func loadConnectionProfile(fs *flag.FlagSet, path string) error {
	if strings.HasPrefix(path, "wdtt:") || strings.HasPrefix(path, "qwdtt:") {
		return errors.New("-profile ожидает путь к файлу, сохраните ссылку в файле с правами 0600")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	opts, err := profileFlags(string(data))
	if err != nil {
		return err
	}
	// Keep the device binding stable across restarts without sharing the machine ID.
	if id, err := os.ReadFile("/etc/machine-id"); err == nil && len(strings.TrimSpace(string(id))) == 32 {
		sum := sha256.Sum256([]byte("qwdtt:" + strings.TrimSpace(string(id))))
		opts["device-id"] = fmt.Sprintf("%x", sum[:16])
	}
	fs.Visit(func(f *flag.Flag) { delete(opts, f.Name) })
	for name, value := range opts {
		if err := fs.Set(name, value); err != nil {
			return fmt.Errorf("некорректный параметр профиля %s", name)
		}
	}
	return nil
}

// O_EXCL refuses existing files, including symlinks and permissive old exports.
func exportWG(path, conf string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(conf + "\n")
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}
