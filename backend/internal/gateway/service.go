package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/payhex/payhex/backend/internal/kit"
	"github.com/payhex/payhex/backend/internal/store"
)

// Service is the unified, purely synchronous PayHex business core.
// Statically enforced (arch_test.go): zero goroutines, zero channels, zero mutexes, zero net/http, zero float.
type Service struct {
	store      *store.Store
	cfg        kit.Config
	evm        EVMProvider
	kyt        KYTProvider
	webhooks   WebhookDeliverer
	alerter    Alerter
	scanAlerts map[string]scanAlertStreak
}

type scanAlertStreak struct {
	consecutive    int
	lastNotifiedAt time.Time
}

func NewService(
	st *store.Store,
	cfg kit.Config,
	evm EVMProvider,
	kyt KYTProvider,
	webhooks WebhookDeliverer,
	alerter Alerter,
) *Service {
	return &Service{
		store:      st,
		cfg:        cfg,
		evm:        evm,
		kyt:        kyt,
		webhooks:   webhooks,
		alerter:    alerter,
		scanAlerts: make(map[string]scanAlertStreak),
	}
}

func enqueueWebhookEventTx[T any](ctx context.Context, q *store.Queries, appID, eventID, eventType string, data T) error {
	now := kit.NowUTC()
	payload, err := json.Marshal(WebhookEnvelope[T]{
		Type:      eventType,
		Timestamp: now,
		Data:      data,
	})
	if err != nil {
		return err
	}
	return q.EnqueueWebhookDelivery(ctx, store.EnqueueWebhookDeliveryParams{
		ID:            kit.NewID("whd"),
		AppID:         appID,
		EventID:       eventID,
		EventType:     eventType,
		PayloadJson:   string(payload),
		NextAttemptAt: now,
		CreatedAt:     now,
		UpdatedAt:     now,
	})
}

func (s *Service) decryptWebhookSecret(appID, raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", fmt.Errorf("missing webhook secret")
	}
	return kit.DecryptEnvelope(s.cfg.MasterKeyBytes, "app:webhook_secret:"+appID, raw)
}

func (s *Service) resolveSigningSecrets(a store.Application) (primary, previous string, err error) {
	primary, err = s.decryptWebhookSecret(a.ID, a.WebhookSecretEnc)
	if err != nil {
		return "", "", err
	}
	if strings.TrimSpace(a.PrevWebhookSecretEnc) != "" {
		if a.PrevWebhookSecretExpiresAt == nil {
			return "", "", fmt.Errorf("missing webhook secret expiry")
		}
		exp, err := time.Parse(time.RFC3339, *a.PrevWebhookSecretExpiresAt)
		if err != nil {
			return "", "", err
		}
		if time.Now().UTC().Before(exp) {
			previous, err = s.decryptWebhookSecret(a.ID, a.PrevWebhookSecretEnc)
			if err != nil {
				return "", "", err
			}
		}
	}
	return primary, previous, nil
}

func toTransferView(r store.Transfer) TransferView {
	return TransferView{
		ID:             r.ID,
		AppID:          r.AppID,
		ReceiverID:     r.ReceiverID,
		OwnerKind:      r.OwnerKind,
		OwnerID:        r.OwnerID,
		ChainCode:      r.ChainCode,
		TokenSymbol:    r.TokenSymbol,
		TokenContract:  r.TokenContract,
		TxHash:         r.TxHash,
		LogIndex:       r.LogIndex,
		FromAddress:    r.FromAddress,
		ToAddress:      r.ToAddress,
		BlockNumber:    r.BlockNumber,
		BlockHash:      r.BlockHash,
		Confirmations:  r.Confirmations,
		RawAmount:      r.RawAmount,
		AmountMicroUSD: r.AmountMicroUsd,
		AmountUSD:      kit.FormatMicroUSD(r.AmountMicroUsd),
		KytStatus:      r.KytStatus,
		KytSummary:     r.KytSummary,
		KytDetailJSON:  r.KytDetailJson,
		Status:         r.Status,
		ManualReason:   r.ManualReason,
		ReviewedBy:     r.ReviewedBy,
		ReviewNote:     r.ReviewNote,
		CreditedAt:     r.CreditedAt,
		SweptAt:        r.SweptAt,
		SweepBatchID:   r.SweepBatchID,
		SweptTxHash:    r.SweptTxHash,
		CreatedAt:      r.CreatedAt,
		UpdatedAt:      r.UpdatedAt,
	}
}

func toTransferViews(rows []store.Transfer) []TransferView {
	out := make([]TransferView, 0, len(rows))
	for _, r := range rows {
		out = append(out, toTransferView(r))
	}
	return out
}

func toPendingTransferView(r store.PendingTransfer) PendingTransferView {
	return PendingTransferView{
		ID:               r.ID,
		ChainCode:        r.ChainCode,
		TxHash:           r.TxHash,
		LogIndex:         r.LogIndex,
		ReceiverID:       r.ReceiverID,
		OwnerKind:        r.OwnerKind,
		OwnerID:          r.OwnerID,
		TokenSymbol:      r.TokenSymbol,
		TokenContract:    r.TokenContract,
		FromAddress:      r.FromAddress,
		ToAddress:        r.ToAddress,
		BlockNumber:      r.BlockNumber,
		Confirmations:    r.Confirmations,
		MinConfirmations: r.MinConfirmations,
		RawAmount:        r.RawAmount,
		AmountMicroUSD:   r.AmountMicroUsd,
		AmountUSD:        kit.FormatMicroUSD(r.AmountMicroUsd),
		DetectedAt:       r.DetectedAt,
		UpdatedAt:        r.UpdatedAt,
	}
}

func toPendingTransferViews(rows []store.PendingTransfer) []PendingTransferView {
	out := make([]PendingTransferView, 0, len(rows))
	for _, r := range rows {
		out = append(out, toPendingTransferView(r))
	}
	return out
}

func b2i(v bool) int64 {
	if v {
		return 1
	}
	return 0
}

// VerifyWebhookKeys catches an incorrect master key before the first delivery.
func (s *Service) VerifyWebhookKeys(ctx context.Context) error {
	apps, err := s.store.Read(ctx).ListApplicationWebhookSecrets(ctx)
	if err != nil {
		return err
	}
	for _, a := range apps {
		if a.WebhookSecretEnc == "" {
			return fmt.Errorf("missing webhook credentials for application %s", a.ID)
		}
		for _, key := range []string{a.WebhookSecretEnc, a.PrevWebhookSecretEnc} {
			if key == "" {
				continue
			}
			if _, err := s.decryptWebhookSecret(a.ID, key); err != nil {
				return fmt.Errorf("cannot decrypt webhook credentials for application %s", a.ID)
			}
		}
	}
	return nil
}
