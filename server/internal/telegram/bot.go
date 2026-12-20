package telegram

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/DesSolo/qwdtt/server/internal/access"
	"github.com/DesSolo/qwdtt/server/internal/diagnostics"
	"github.com/DesSolo/qwdtt/server/internal/profile"
)

func Run(ctx context.Context, token string, adminIDstr string, svc *access.Service, diag *diagnostics.State) {
	if token == "" || adminIDstr == "" {
		return
	}
	adminID, _ := strconv.ParseInt(adminIDstr, 10, 64)
	if adminID == 0 {
		return
	}

	client := New(token, adminID)
	bot := adminBot{client: client, svc: svc, diag: diag}
	botLog(client.SetCommands(ctx))
	offset := 0
	for ctx.Err() == nil {
		updates, err := client.Updates(ctx, offset)
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
				continue
			}
		}
		for _, u := range updates {
			if ctx.Err() != nil {
				return
			}
			offset = u.ID + 1
			if cb := u.Callback; cb != nil && cb.Message.Chat.ID == adminID {
				botLog(client.Answer(ctx, cb.ID))
				bot.callback(ctx, cb.Data)
			}
			if msg := u.Message; msg != nil && msg.Chat.ID == adminID {
				bot.message(ctx, strings.TrimSpace(msg.Text))
			}
		}
	}
}

func botLog(err error) {
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("[BOT] %v", err)
	}
}

func (b *adminBot) publicIP(ctx context.Context) string {
	if b.ip != "" {
		return b.ip
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.ipify.org", nil)
	if err != nil {
		return "YOUR_SERVER_IP"
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "YOUR_SERVER_IP"
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 128))
	if err != nil || resp.StatusCode != http.StatusOK {
		return "YOUR_SERVER_IP"
	}
	b.ip = strings.TrimSpace(string(data))
	return b.ip
}

type botStep int

const (
	idle botStep = iota
	askDays
	choosePorts
	askPorts
	askHash
)

type adminBot struct {
	client           *Client
	ip               string
	svc              *access.Service
	diag             *diagnostics.State
	step             botStep
	owner            bool
	days, maxDevices int
	ports            string
}

func (b *adminBot) reply(ctx context.Context, text string) {
	botLog(b.client.Send(ctx, text, nil))
}

func (b *adminBot) change(ctx context.Context, pass string, change access.Change, success string) {
	if _, err := change(pass); err != nil {
		b.reply(ctx, "❌ Не удалось изменить доступ. Проверьте /list и журнал сервера.")
		return
	}
	b.reply(ctx, fmt.Sprintf(success, pass))
}

func (b *adminBot) callback(ctx context.Context, data string) {
	action, pass, _ := strings.Cut(data, "_")
	switch action {
	case "viewpass":
		b.sendPasswordDetails(ctx, pass)
	case "deact":
		b.change(ctx, pass, b.svc.Deactivate, "⏸ Пароль `%s` деактивирован")
	case "react":
		b.change(ctx, pass, b.svc.Activate, "✅ Пароль `%s` активирован")
	case "unbind":
		b.change(ctx, pass, b.svc.Unbind(""), "✅ Все устройства отвязаны от пароля `%s`")
	case "delpass":
		b.change(ctx, pass, b.svc.Delete, "✅ Пароль `%s` и его устройства удалены")
	case "mainlink":
		b.promptPorts(ctx, true)
	case "ports":
		if b.step != choosePorts {
			return
		}
		switch pass {
		case "def":
			b.ports = "56000,56001,9000"
			b.step = askHash
			b.reply(ctx, vkHashPrompt)
		case "custom":
			b.step = askPorts
			b.reply(ctx, "⚙️ Укажите через запятую 3 порта (DTLS,WG,TUN):\nНапример: 56000,56001,9000")
		}
	case "getfile":
		b.sendAccessFile(ctx, pass)
	case "deldev":
		if err := b.svc.RemoveDevice(pass); err != nil {
			b.reply(ctx, "❌ Не удалось удалить устройство")
			return
		}
		b.reply(ctx, fmt.Sprintf("✅ Устройство `%s` удалено", pass))
	case "backlist":
		b.sendPasswordList(ctx)
	}
}

func (b *adminBot) promptPorts(ctx context.Context, owner bool) {
	b.step, b.owner = choosePorts, owner
	text := "⚙️ Использовать стандартные порты (56000, 56001, 9000)?"
	if owner {
		text = "⚙️ Использовать стандартные порты для главного пароля (56000, 56001, 9000)?"
	}
	var keyboard [][]map[string]any
	keyboard = append(keyboard, []map[string]any{
		{"text": "Да", "callback_data": "ports_def"},
		{"text": "Нет", "callback_data": "ports_custom"},
	})

	botLog(b.client.Send(ctx, text, map[string]any{"inline_keyboard": keyboard}))
}

func parseAccessDuration(input string) (days, devices int, ok bool) {
	args := strings.Fields(input)
	if len(args) == 0 {
		return 0, 0, false
	}
	days, err := strconv.Atoi(args[0])
	if err != nil || days < 1 || days > 365 {
		return 0, 0, false
	}
	devices = 1
	if len(args) > 1 {
		if n, err := strconv.Atoi(args[1]); err == nil && n > 0 {
			devices = n
		}
	}
	return days, devices, true
}

func (b *adminBot) message(ctx context.Context, cmd string) {
	if strings.HasPrefix(cmd, "/") {
		b.step = idle
	}
	switch b.step {
	case askDays:
		days, devices, ok := parseAccessDuration(cmd)
		if !ok {
			b.reply(ctx, "❌ Неверное значение. Укажите число от 1 до 365.")
			return
		}
		b.days, b.maxDevices = days, devices
		b.promptPorts(ctx, false)
		return
	case askPorts:
		parts := strings.Split(cmd, ",")
		if len(parts) != 3 {
			b.reply(ctx, "❌ Укажите 3 порта через запятую (например: 56000,56001,9000)")
			return
		}
		for i, part := range parts {
			parts[i] = strings.TrimSpace(part)
			port, err := strconv.Atoi(parts[i])
			if err != nil || port < 1 || port > 65535 {
				b.reply(ctx, "❌ Неверный порт. Повторите ввод:")
				return
			}
		}
		b.ports = strings.Join(parts, ",")
		b.step = askHash
		b.reply(ctx, vkHashPrompt)
		return
	case askHash:
		b.issueProfile(ctx, cmd)
		return
	}

	if cmd == "/start" || cmd == "/help" {
		botLog(b.client.Send(ctx, "🤖 *qWDTT VPN Manager*\n\n/new — Создать пароль\n/list — Список паролей\n/diag — Что приходило от клиентов через VK", nil))
	} else if strings.HasPrefix(cmd, "/new ") || cmd == "/new" {
		if days, devices, ok := parseAccessDuration(strings.TrimPrefix(cmd, "/new")); ok {
			b.days, b.maxDevices = days, devices
			b.promptPorts(ctx, false)
			return
		}
		if len(b.svc.List()) >= access.Limit {
			botLog(b.client.Send(ctx, fmt.Sprintf("❌ Лимит паролей: максимум %d активных. Удалите ненужный пароль через /list.", access.Limit), nil))
			return
		}

		b.step = askDays
		botLog(b.client.Send(ctx, "📅 Введите срок действия пароля в днях (1–365) и (опционально) лимит устройств через пробел:\n\n_Примеры:_\n`30` — месяц, 1 устройство\n`30 3` — месяц, до 3 устройств", nil))
	} else if cmd == "/list" {
		b.sendPasswordList(ctx)
	} else if cmd == "/diag" {
		botLog(b.client.Send(ctx, b.diag.Report(), nil))
	}
}

func (b *adminBot) issueProfile(ctx context.Context, cmd string) {
	hash := strings.ReplaceAll(cmd, " ", "")
	if strings.Contains(hash, "http") || strings.Contains(hash, "/") {
		botLog(b.client.Send(ctx, "❌ Пожалуйста, отправьте только хеш (или несколько хешей через запятую). Ссылки не поддерживаются.", nil))
		return
	}
	if hash == "-" {
		hash = ""
	}
	b.step = idle

	if b.owner {
		b.owner = false
		srvIP := b.publicIP(ctx)

		mainPass := b.svc.Owner()

		mainName := fmt.Sprintf("qWDTT - Main (%s)", srvIP)
		qwdttLink := profile.Link(b.diag, mainName, srvIP, hash, mainPass)

		msgText := fmt.Sprintf("🔗 *Быстрая ссылка qWDTT для главного пароля:* `%s`", qwdttLink)
		if link := profile.Legacy(srvIP, b.ports, mainPass, hash); link != "" {
			msgText += fmt.Sprintf("\n\n🔗 *Legacy ссылка:*\n`%s`", link)
		}
		botLog(b.client.Send(ctx, msgText, nil))

		configJSON := profile.File(b.diag, mainName, srvIP, hash, mainPass)
		fileName := fmt.Sprintf("qwdtt_main_%s.conf", srvIP)
		botLog(b.client.File(ctx, fileName, configJSON))
		return
	}

	newPass, created, err := b.svc.Create(access.Entry{
		ExpiresAt: access.ExpiresIn(b.days), MaxDevices: b.maxDevices, VkHash: hash, Ports: b.ports,
	})
	if err != nil {
		if errors.Is(err, access.ErrLimit) {
			botLog(b.client.Send(ctx, fmt.Sprintf("❌ Лимит паролей: максимум %d активных. Удалите ненужный пароль через /list.", access.Limit), nil))
		} else {
			botLog(b.client.Send(ctx, "❌ Не удалось создать пароль. Проверьте /list и журнал сервера.", nil))
		}
		return
	}
	newLabel, expiresAt := created.Label, created.ExpiresAt
	expDate := time.Unix(expiresAt, 0).Format("02.01.2006")
	srvIP := b.publicIP(ctx)
	qwdttLink := profile.Link(b.diag, newLabel, srvIP, hash, newPass)

	msgText := fmt.Sprintf("👤 Имя: *%s*\n🔑 Новый пароль:\n`%s`\n\n⏰ Действует %d дн. (до %s)\n📱 Лимит: %d устройств\nОжидает первого подключения\n\n🔗 *Быстрая ссылка qWDTT:* `%s`", newLabel, newPass, b.days, expDate, b.maxDevices, qwdttLink)
	if link := profile.Legacy(srvIP, b.ports, newPass, hash); link != "" {
		msgText += fmt.Sprintf("\n\n🔗 *Legacy ссылка:* `%s`", link)
	}
	botLog(b.client.Send(ctx, msgText, nil))

	configJSON := profile.File(b.diag, newLabel, srvIP, hash, newPass)
	fileName := fmt.Sprintf("qwdtt_%s.conf", newPass)
	botLog(b.client.File(ctx, fileName, configJSON))
}

const vkHashPrompt = "🔑 Укажите VK хеш (или несколько через запятую). Если хеш не нужен, отправьте «-»."
