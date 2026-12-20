package telegram

import (
	"context"
	"fmt"
	"time"

	"github.com/DesSolo/qwdtt/server/internal/access"
	"github.com/DesSolo/qwdtt/server/internal/profile"
)

func (b *adminBot) sendAccessFile(ctx context.Context, pass string) {
	srvIP := b.publicIP(ctx)

	entry, exists := b.svc.Lookup(pass)
	if exists && entry != nil {
		configJSON := profile.File(b.diag, access.Label(entry, pass, 0), srvIP, entry.VkHash, pass)

		fileName := fmt.Sprintf("qwdtt_%s.conf", pass)
		botLog(b.client.File(ctx, fileName, configJSON))
	} else {
		botLog(b.client.Send(ctx, "❌ Пароль не найден", nil))
	}
}

func (b *adminBot) sendPasswordDetails(ctx context.Context, pass string) {
	srvIP := b.publicIP(ctx)

	entry, exists := b.svc.Lookup(pass)
	if !exists || entry == nil {
		botLog(b.client.Send(ctx, "❌ Пароль не найден", nil))
		return
	}
	txt := fmt.Sprintf("👤 *Имя:* %s\n🔑 *Пароль:* `%s`\n", access.Label(entry, pass, 0), pass)
	{
		qwdttLink := profile.Link(b.diag, access.Label(entry, pass, 0), srvIP, entry.VkHash, pass)
		txt += fmt.Sprintf("🔗 *Ссылка qWDTT:* `%s`\n", qwdttLink)
		if link := profile.Legacy(srvIP, entry.Ports, pass, entry.VkHash); link != "" {
			txt += fmt.Sprintf("🔗 *Legacy ссылка:* `%s`\n", link)
		}
	}
	if entry.IsDeactivated {
		txt += "🔴 Статус: *ДЕАКТИВИРОВАН*\n"
	} else {
		txt += "🟢 Статус: *АКТИВЕН*\n"
	}

	if entry.ExpiresAt > 0 {
		expireTime := time.Unix(entry.ExpiresAt, 0)
		remaining := time.Until(expireTime)
		if remaining > 0 {
			txt += fmt.Sprintf("⏰ Истекает: %s (через %dd)\n", expireTime.Format("02.01.2006"), int(remaining.Hours()/24))
		} else {
			txt += "⏰ *ИСТЁК* ❌\n"
		}
	} else {
		txt += "⏰ Бессрочный ♾\n"
	}

	txt += fmt.Sprintf("\n📊 *Трафик:*\n• Скачано: %.2f MB\n• Отдано: %.2f MB\n", float64(entry.DownBytes)/(1024*1024), float64(entry.UpBytes)/(1024*1024))

	limit := entry.MaxDevices
	if limit <= 0 {
		limit = 1
	}

	ids := entry.BoundIDs()
	txt += fmt.Sprintf("\n📱 *Привязанные устройства* (%d/%d):\n", len(ids), limit)
	for i, id := range ids {
		dev, devExists := b.svc.DeviceInfo(id)
		if devExists {
			txt += fmt.Sprintf("• [%d] ID: `%s`\n  IP: `%s`\n  📊 ↑%.1f MB / ↓%.1f MB\n", i+1, id, dev.IP, float64(dev.UpBytes)/(1024*1024), float64(dev.DownBytes)/(1024*1024))
		} else {
			txt += fmt.Sprintf("• [%d] ID: `%s` (удалено)\n", i+1, id)
		}
	}

	var kb []map[string]any
	kb = append(kb, map[string]any{
		"text":          "📂 Получить .conf файл",
		"callback_data": "getfile_" + pass,
	})

	if len(ids) == 0 {
		txt += "_Ожидает первого подключения..._\n"
	} else {
		kb = append(kb, map[string]any{
			"text":          "🗑 Отвязать ВСЕ устройства",
			"callback_data": "unbind_" + pass,
		})
	}

	blocked := entry.IsDeactivated

	if blocked {
		kb = append(kb, map[string]any{
			"text":          "✅ Активировать",
			"callback_data": "react_" + pass,
		})
	} else {
		kb = append(kb, map[string]any{
			"text":          "⏸ Деактивировать",
			"callback_data": "deact_" + pass,
		})
	}
	kb = append(kb, map[string]any{
		"text":          "❌ Удалить пароль",
		"callback_data": "delpass_" + pass,
	})
	kb = append(kb, map[string]any{
		"text":          "◀️ Назад к списку",
		"callback_data": "backlist",
	})
	var keyboard [][]map[string]any
	for _, btn := range kb {
		keyboard = append(keyboard, []map[string]any{btn})
	}
	botLog(b.client.Send(ctx, txt, map[string]any{"inline_keyboard": keyboard}))
}

func (b *adminBot) sendPasswordList(ctx context.Context) {
	entries := b.svc.List()
	txt := "🔐 *Пароли:*\n\n"
	txt += fmt.Sprintf("🔒 Главный: `%s` (владелец)\n\n", b.svc.Owner())

	var inlineKb []map[string]any
	inlineKb = append(inlineKb, map[string]any{
		"text":          "🔗 Ссылка на главный пароль",
		"callback_data": "mainlink",
	})

	if len(entries) == 0 {
		txt += "_Нет сгенерированных паролей._\n"
	} else {
		txt += fmt.Sprintf("_Активно: %d/%d_\n\n", len(entries), access.Limit)
		index := 0
		for p, entry := range entries {
			index++
			label := access.Label(entry, p, index)
			status := "🟢"
			if entry.DeviceID != "" || len(entry.DeviceIDs) > 0 {
				status = "🔗"
			}
			expiry := "♾"
			if entry.ExpiresAt > 0 {
				remaining := time.Until(time.Unix(entry.ExpiresAt, 0))
				if remaining > 0 {
					expiry = fmt.Sprintf("%dd", int(remaining.Hours()/24)+1)
				} else {
					expiry = "❌"
				}
			}
			txt += fmt.Sprintf("%s *%s* (%s)\n", status, label, expiry)
			inlineKb = append(inlineKb, map[string]any{
				"text":          "🔍 " + label,
				"callback_data": "viewpass_" + p,
			})
		}
	}

	txt += "\n🟢 = свободен | 🔗 = привязан"

	var replyMarkup any
	if len(inlineKb) > 0 {
		var keyboard [][]map[string]any
		for _, btn := range inlineKb {
			keyboard = append(keyboard, []map[string]any{btn})
		}
		replyMarkup = map[string]any{"inline_keyboard": keyboard}
	}

	botLog(b.client.Send(ctx, txt, replyMarkup))
}
