package profile

import (
	"encoding/base64"
	"encoding/json"
	neturl "net/url"
	"testing"

	"github.com/DesSolo/qwdtt/server/internal/diagnostics"
)

const diagVectorToken = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"

func TestQwdttLinkCarriesPortAndServerKey(t *testing.T) {
	serverDiag := diagnostics.New(nil)
	secret, err := base64.RawURLEncoding.DecodeString(diagVectorToken)
	if err != nil {
		t.Fatal(err)
	}
	if err := serverDiag.Configure(secret); err != nil {
		t.Fatal(err)
	}
	serverDiag.SetPort("raw", "0.0.0.0:56003")
	serverDiag.SetPort("dtls", "0.0.0.0:56010")
	link := Link(serverDiag, "Имя & co", "203.0.113.5", "hash1,hash2", "p@ss word")
	u, err := neturl.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Scheme != "qwdtt" || u.Host != "config" {
		t.Fatalf("link %s", link)
	}
	if q.Get("peer") != "203.0.113.5:56010" || q.Get("dk") != diagVectorToken ||
		q.Get("pass") != "p@ss word" || q.Get("name") != "Имя & co" || q.Get("raw") != "56003" {
		t.Fatalf("link %s → %v", link, q)
	}
	var conf qwdttConfFile
	if err := json.Unmarshal(File(serverDiag, `My "srv"`, "203.0.113.5", "h", "p"), &conf); err != nil {
		t.Fatal(err)
	}
	if conf.Peer != "203.0.113.5:56010" || conf.DiagKey != diagVectorToken || conf.Name != `My "srv"` {
		t.Fatalf("conf %+v", conf)
	}
}
