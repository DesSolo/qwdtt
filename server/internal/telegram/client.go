// Package telegram implements the subset of the Bot API used by the server.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"time"
)

type Client struct {
	baseURL string
	chatID  int64
	http    *http.Client
}

func New(token string, chatID int64) *Client {
	return &Client{baseURL: "https://api.telegram.org/bot" + token + "/", chatID: chatID, http: &http.Client{Timeout: 65 * time.Second}}
}

type Message struct {
	Chat struct {
		ID int64 `json:"id"`
	} `json:"chat"`
	Text string `json:"text"`
}

type Update struct {
	ID       int      `json:"update_id"`
	Message  *Message `json:"message"`
	Callback *struct {
		ID      string  `json:"id"`
		Data    string  `json:"data"`
		Message Message `json:"message"`
	} `json:"callback_query"`
}

func (c *Client) Updates(ctx context.Context, offset int) ([]Update, error) {
	var result struct {
		OK      bool     `json:"ok"`
		Updates []Update `json:"result"`
	}
	path := fmt.Sprintf("getUpdates?timeout=60&offset=%d", offset)
	if err := c.request(ctx, path, "", nil, &result); err != nil {
		return nil, err
	}
	if !result.OK {
		return nil, errors.New("telegram rejected getUpdates")
	}
	return result.Updates, nil
}

// The request URL contains the bot token. Never return the underlying URL error.
func (c *Client) request(ctx context.Context, path, contentType string, body io.Reader, result any) error {
	method := http.MethodGet
	if body != nil {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return errors.New("invalid Telegram request")
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("Telegram request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Telegram HTTP %d", resp.StatusCode)
	}
	if result != nil {
		return json.NewDecoder(resp.Body).Decode(result)
	}
	_, err = io.Copy(io.Discard, resp.Body)
	return err
}

func (c *Client) post(ctx context.Context, method string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return c.request(ctx, method, "application/json", bytes.NewReader(data), nil)
}

func (c *Client) SetCommands(ctx context.Context) error {
	return c.post(ctx, "setMyCommands", map[string]any{"commands": []map[string]string{
		{"command": "new", "description": "Создать временный пароль"},
		{"command": "list", "description": "Управление доступами"},
	}})
}

func (c *Client) Answer(ctx context.Context, id string) error {
	return c.post(ctx, "answerCallbackQuery", map[string]string{"callback_query_id": id})
}

func (c *Client) Send(ctx context.Context, text string, markup any) error {
	payload := map[string]any{"chat_id": c.chatID, "text": text, "parse_mode": "Markdown"}
	if markup != nil {
		payload["reply_markup"] = markup
	}
	return c.post(ctx, "sendMessage", payload)
}

func (c *Client) File(ctx context.Context, name string, data []byte) error {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("document", name)
	if err != nil {
		return err
	}
	if _, err = part.Write(data); err != nil {
		return err
	}
	if err = writer.WriteField("chat_id", strconv.FormatInt(c.chatID, 10)); err != nil {
		return err
	}
	if err = writer.Close(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return c.request(ctx, "sendDocument", writer.FormDataContentType(), &body, nil)
}
