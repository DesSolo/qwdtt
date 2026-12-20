package telegram

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/getUpdates":
			if r.URL.Query().Get("offset") != "42" {
				t.Error("wrong offset")
			}
			w.Write([]byte(`{"ok":true,"result":[{"update_id":42,"callback_query":{"data":"ports_def","message":{"chat":{"id":12}}}}]}`))
		case "/sendMessage":
			var payload struct {
				ID   int64 `json:"chat_id"`
				Text string
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.ID != 12 || payload.Text != "test" {
				t.Error("invalid message")
			}
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	c := New("test-secret", 12)
	c.baseURL = srv.URL + "/"
	updates, err := c.Updates(t.Context(), 42)
	if err != nil || len(updates) != 1 || updates[0].Callback.Message.Chat.ID != 12 {
		t.Fatal("invalid updates", err)
	}
	if err := c.Send(t.Context(), "test", nil); err != nil {
		t.Fatal(err)
	}
	c.baseURL = "://test-secret/"
	if err := c.Answer(t.Context(), "id"); err == nil || strings.Contains(err.Error(), "test-secret") {
		t.Fatal("invalid URL error exposes token")
	}
}
