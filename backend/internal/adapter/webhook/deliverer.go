package webhook

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/payhex/payhex/backend/internal/adapter/httpx"
	standardwebhooks "github.com/standard-webhooks/standard-webhooks/libraries/go"
)

// Deliverer sends SSRF-hardened Standard Webhooks HTTP POST notifications with
// zero-downtime dual-secret rotation support (space-delimited v1 signatures).
type Deliverer struct {
	hc *httpx.Client
}

func NewDeliverer(allowPrivate bool) *Deliverer {
	return &Deliverer{hc: httpx.New(8*time.Second, allowPrivate)}
}

// Deliver signs payload with primarySecret (and optionally prevSecret during a 24h rotation grace window).
func (d *Deliverer) Deliver(ctx context.Context, targetURL, primarySecret, prevSecret, eventID, payload string) (int, error) {
	wh, err := standardwebhooks.NewWebhook(primarySecret)
	if err != nil {
		return 0, fmt.Errorf("invalid webhook secret: %w", err)
	}
	now := time.Now().UTC()
	sig, err := wh.Sign(eventID, now, []byte(payload))
	if err != nil {
		return 0, fmt.Errorf("sign webhook: %w", err)
	}
	if prev := strings.TrimSpace(prevSecret); prev != "" && prev != primarySecret {
		if prevWH, pErr := standardwebhooks.NewWebhook(prev); pErr == nil {
			if prevSig, sErr := prevWH.Sign(eventID, now, []byte(payload)); sErr == nil && prevSig != "" {
				sig = sig + " " + prevSig
			}
		}
	}
	headers := map[string]string{
		"Content-Type":      "application/json",
		"User-Agent":        "PayHex-Webhook/1.0",
		"webhook-id":        eventID,
		"webhook-timestamp": strconv.FormatInt(now.Unix(), 10),
		"webhook-signature": sig,
	}
	status, _, err := d.hc.Do(ctx, http.MethodPost, targetURL, headers, []byte(payload))
	if err != nil {
		return status, err
	}
	if status < 200 || status >= 300 {
		return status, fmt.Errorf("webhook target returned HTTP %d", status)
	}
	return status, nil
}
