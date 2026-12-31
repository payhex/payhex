package alert

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/payhex/payhex/backend/internal/adapter/httpx"
	"github.com/payhex/payhex/backend/internal/kit"
)

// Notifier emits structured slog records and optionally pushes alerts directly to a Webhook URL
// or Telegram Bot API (P0/P1 -> urgent chat, P2 -> normal chat) with zero sidecar containers.
type Notifier struct {
	hc            *httpx.Client
	webhookURL    string
	telegramToken string
	urgentChatID  string
	normalChatID  string
	logger        *slog.Logger
}

func NewNotifier(cfg kit.Config) *Notifier {
	return &Notifier{
		hc:            httpx.New(6*time.Second, cfg.DevMode),
		webhookURL:    strings.TrimSpace(cfg.AlertWebhookURL),
		telegramToken: strings.TrimSpace(cfg.TelegramBotToken),
		urgentChatID:  strings.TrimSpace(cfg.TelegramUrgentChatID),
		normalChatID:  strings.TrimSpace(cfg.TelegramNormalChatID),
		logger:        slog.Default(),
	}
}

func (n *Notifier) Notify(ctx context.Context, severity, title, detail string) {
	sev := strings.ToLower(strings.TrimSpace(severity))
	if sev == "" {
		sev = "p1"
	}
	safeTitle := kit.RedactSensitive(title)
	safeDetail := kit.RedactSensitive(detail)
	ts := kit.NowUTC()

	n.logger.Error("payhex_alert", "severity", sev, "title", safeTitle, "detail", safeDetail)
	if n == nil || n.hc == nil {
		return
	}

	reqCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 6*time.Second)
	defer cancel()

	if n.webhookURL != "" {
		body, _ := json.Marshal(map[string]string{
			"ts":       ts,
			"severity": sev,
			"title":    safeTitle,
			"detail":   safeDetail,
		})
		_, _, _ = n.hc.Do(reqCtx, http.MethodPost, n.webhookURL, map[string]string{"Content-Type": "application/json"}, body)
	}

	if n.telegramToken != "" {
		chatID := n.urgentChatID
		if sev == "p2" && n.normalChatID != "" {
			chatID = n.normalChatID
		}
		if chatID == "" {
			chatID = n.normalChatID
		}
		if chatID != "" {
			prefix := "[PayHex P1 ALERT]"
			switch sev {
			case "p0":
				prefix = "[PayHex P0 CRITICAL]"
			case "p2":
				prefix = "[PayHex P2 NOTICE]"
			}
			text := fmt.Sprintf("%s\n%s\n\n%s\n\nTime: %s", prefix, safeTitle, safeDetail, ts)
			if len(text) > 3950 {
				text = text[:3940] + "\n...[truncated]"
			}
			body, _ := json.Marshal(map[string]any{
				"chat_id":                  chatID,
				"text":                     text,
				"disable_web_page_preview": true,
			})
			endpoint := "https://api.telegram.org/bot" + n.telegramToken + "/sendMessage"
			_, _, _ = n.hc.Do(reqCtx, http.MethodPost, endpoint, map[string]string{"Content-Type": "application/json"}, body)
		}
	}
}
