package gateway

import (
	"context"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/payhex/payhex/backend/internal/kit"
	"github.com/payhex/payhex/backend/internal/store"
)

var reSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9\-]{1,62}[a-z0-9]$`)

func (s *Service) PublicChains(ctx context.Context) ([]PublicChainOption, error) {
	if s.evm == nil {
		return []PublicChainOption{}, nil
	}
	settings, err := s.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	if settings.MaintenanceFreeze {
		return []PublicChainOption{}, nil
	}
	rows, err := s.store.Read(ctx).ListEVMChains(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]PublicChainOption, 0, len(rows))
	for _, row := range rows {
		if !s.payable(row) {
			continue
		}
		spec, ok := s.evm.ChainSpec(row.Code)
		if !ok {
			continue
		}
		out = append(out, PublicChainOption{
			Code:                spec.Code,
			ChainID:             spec.ChainID,
			DisplayName:         spec.DisplayName,
			NetworkStandard:     spec.NetworkStandard,
			ExchangeNetworkHint: spec.ExchangeNetworkHint,
			EstimatedArrival:    spec.EstimatedArrival,
			Recommended:         spec.Recommended,
			ExplorerBaseURL:     spec.ExplorerBaseURL,
			MinConfirmations:    spec.MinConfirmations,
			Tokens:              spec.Tokens,
		})
	}
	return out, nil
}

// GetOrCreateDepositAccount idempotently provisions a long-lived deposit account and active address.
func (s *Service) GetOrCreateDepositAccount(ctx context.Context, a store.Application, externalUserID string, metadata map[string]string) (DepositAccountView, error) {
	extID := strings.TrimSpace(externalUserID)
	if extID == "" || len(extID) > 128 {
		return DepositAccountView{}, kit.BadRequest("invalid_external_user_id", "external_user_id must be 1–128 characters", "external_user_id")
	}
	metaJSON, err := kit.MarshalMetadata(metadata)
	if err != nil {
		return DepositAccountView{}, kit.BadRequest("invalid_metadata", err.Error(), "metadata")
	}

	var acct store.DepositAccount
	err = s.store.WithinTx(ctx, func(txCtx context.Context) error {
		q := s.store.Write(txCtx)
		existing, err := q.GetDepositAccountByExternalUser(txCtx, store.GetDepositAccountByExternalUserParams{
			AppID:          a.ID,
			ExternalUserID: extID,
		})
		if err == nil {
			acct = existing
			return nil
		}
		if !store.IsNotFound(err) {
			return err
		}
		if err := s.requireCollection(txCtx); err != nil {
			return err
		}
		now := kit.NowUTC()
		id := kit.NewID("dep")
		if err := q.CreateDepositAccount(txCtx, store.CreateDepositAccountParams{
			ID:             id,
			AppID:          a.ID,
			ExternalUserID: extID,
			MetadataJson:   metaJSON,
			CreatedAt:      now,
			UpdatedAt:      now,
		}); err != nil {
			return err
		}
		acct, err = q.GetDepositAccountByID(txCtx, id)
		if err != nil {
			return err
		}
		_, _, err = s.provisionActiveReceiver(txCtx, a.ID, a.AppHashHex, OwnerDepositAccount, acct.ID)
		return err
	})
	if err != nil {
		return DepositAccountView{}, err
	}
	return s.buildDepositView(ctx, acct)
}

func (s *Service) GetDepositAccount(ctx context.Context, appID, depID string) (DepositAccountView, error) {
	acct, err := s.store.Read(ctx).GetDepositAccountByID(ctx, depID)
	if err != nil {
		if store.IsNotFound(err) {
			return DepositAccountView{}, kit.NotFound("Deposit account not found")
		}
		return DepositAccountView{}, err
	}
	if appID != "" && acct.AppID != appID {
		return DepositAccountView{}, kit.NotFound("Deposit account not found")
	}
	return s.buildDepositView(ctx, acct)
}

func (s *Service) RotateDepositAddress(ctx context.Context, a store.Application, depID, reason string) (DepositAccountView, error) {
	acct, err := s.store.Read(ctx).GetDepositAccountByID(ctx, depID)
	if err != nil || acct.AppID != a.ID {
		return DepositAccountView{}, kit.NotFound("Deposit account not found")
	}
	err = s.store.WithinTx(ctx, func(txCtx context.Context) error {
		q := s.store.Write(txCtx)
		active, err := q.GetActiveReceiverByOwner(txCtx, store.GetActiveReceiverByOwnerParams{OwnerKind: OwnerDepositAccount, OwnerID: acct.ID})
		if err != nil && !store.IsNotFound(err) {
			return err
		}
		_, err = s.rotateReceiver(txCtx, a, OwnerDepositAccount, acct.ID, active.ID)
		if err != nil {
			return err
		}
		return s.store.AppendAudit(txCtx, a.ID, "receivers.rotate", "deposit_account", acct.ID, map[string]any{"reason": reason}, "")
	})
	if err != nil {
		return DepositAccountView{}, err
	}
	return s.buildDepositView(ctx, acct)
}

func (s *Service) buildDepositView(ctx context.Context, acct store.DepositAccount) (DepositAccountView, error) {
	q := s.store.Read(ctx)
	receivers, err := q.ListReceiversByOwner(ctx, store.ListReceiversByOwnerParams{
		OwnerKind: OwnerDepositAccount,
		OwnerID:   acct.ID,
	})
	if err != nil {
		return DepositAccountView{}, err
	}
	var activeAddr string
	var quarPrev bool
	for _, r := range receivers {
		if r.QuarantinedAt == nil && r.RetiredAt == nil && activeAddr == "" {
			activeAddr = kit.EIP55Checksum(r.Address)
		}
		if r.QuarantinedAt != nil {
			quarPrev = true
		}
	}
	total, err := q.SumCreditedTransfersByOwner(ctx, store.SumCreditedTransfersByOwnerParams{
		OwnerKind: OwnerDepositAccount,
		OwnerID:   acct.ID,
	})
	if err != nil {
		return DepositAccountView{}, err
	}
	pend, err := q.ListPendingTransfersByOwner(ctx, store.ListPendingTransfersByOwnerParams{
		OwnerKind: OwnerDepositAccount,
		OwnerID:   acct.ID,
	})
	if err != nil {
		return DepositAccountView{}, err
	}
	chains, err := s.PublicChains(ctx)
	if err != nil {
		return DepositAccountView{}, err
	}
	if len(chains) == 0 {
		activeAddr = ""
	}
	return DepositAccountView{
		ID:                  acct.ID,
		AppID:               acct.AppID,
		ExternalUserID:      acct.ExternalUserID,
		Metadata:            kit.ParseMetadata(acct.MetadataJson),
		Address:             activeAddr,
		QuarantinedPrevious: quarPrev,
		CreditedMicroUSD:    total,
		CreditedUSD:         kit.FormatMicroUSD(total),
		PendingTransfers:    toPendingTransferViews(pend),
		Chains:              chains,
		CreatedAt:           acct.CreatedAt,
	}, nil
}

type CreateOrderInput struct {
	ExternalOrderID string
	AmountUSD       string
	RedirectURL     string
	ExpiresMinutes  int
	PayerEmail      string
	PayerNote       string
	Metadata        map[string]string
	PaymentLinkID   *string
}

func (s *Service) CreatePaymentOrder(ctx context.Context, a store.Application, in CreateOrderInput) (PaymentOrderView, error) {
	extID := strings.TrimSpace(in.ExternalOrderID)
	if extID == "" || len(extID) > 128 {
		return PaymentOrderView{}, kit.BadRequest("invalid_external_order_id", "external_order_id must be 1–128 characters", "external_order_id")
	}
	amtMicro, err := kit.ParseUSDToMicro(in.AmountUSD)
	if err != nil {
		return PaymentOrderView{}, kit.BadRequest("invalid_amount", err.Error(), "amount_usd")
	}
	if amtMicro <= 0 {
		return PaymentOrderView{}, kit.BadRequest("invalid_amount", "Order amount must be greater than zero", "amount_usd")
	}
	if err := kit.ValidateRedirectURL(in.RedirectURL, s.cfg.DevMode); err != nil {
		return PaymentOrderView{}, kit.BadRequest("invalid_redirect_url", err.Error(), "redirect_url")
	}
	metaJSON, err := kit.MarshalMetadata(in.Metadata)
	if err != nil {
		return PaymentOrderView{}, kit.BadRequest("invalid_metadata", err.Error(), "metadata")
	}
	expMin := in.ExpiresMinutes
	if expMin <= 0 {
		expMin = 60
	}
	if expMin < 5 || expMin > 1440 {
		return PaymentOrderView{}, kit.BadRequest("invalid_expires_minutes", "expires_minutes must be between 5 and 1440", "expires_minutes")
	}

	pubToken, err := kit.NewPublicToken()
	if err != nil {
		return PaymentOrderView{}, err
	}
	var order store.PaymentOrder
	err = s.store.WithinTx(ctx, func(txCtx context.Context) error {
		q := s.store.Write(txCtx)
		existing, err := q.GetPaymentOrderByExternalID(txCtx, store.GetPaymentOrderByExternalIDParams{
			AppID:           a.ID,
			ExternalOrderID: extID,
		})
		if err == nil {
			if existing.AmountMicroUsd != amtMicro {
				return kit.Conflict("external_order_amount_mismatch", "An order with this external_order_id already exists with a different amount")
			}
			order = existing
			return nil
		}
		if !store.IsNotFound(err) {
			return err
		}
		if err := s.requireCollection(txCtx); err != nil {
			return err
		}
		if a.OrderToleranceMicroUsd >= amtMicro {
			return kit.BadRequest("invalid_tolerance", "Order amount must exceed the payment tolerance", "amount_usd")
		}
		nowTime := time.Now().UTC()
		now := nowTime.Format(time.RFC3339)
		expiresAt := nowTime.Add(time.Duration(expMin) * time.Minute).Format(time.RFC3339)
		id := kit.NewID("pay")
		if err := q.CreatePaymentOrder(txCtx, store.CreatePaymentOrderParams{
			ID:                id,
			AppID:             a.ID,
			ExternalOrderID:   extID,
			PublicToken:       pubToken,
			PaymentLinkID:     in.PaymentLinkID,
			PayerEmail:        strings.TrimSpace(in.PayerEmail),
			PayerNote:         strings.TrimSpace(in.PayerNote),
			MetadataJson:      metaJSON,
			AmountMicroUsd:    amtMicro,
			ToleranceMicroUsd: a.OrderToleranceMicroUsd,
			RedirectUrl:       strings.TrimSpace(in.RedirectURL),
			ExpiresAt:         expiresAt,
			CreatedAt:         now,
			UpdatedAt:         now,
		}); err != nil {
			return err
		}
		order, err = q.GetPaymentOrderByID(txCtx, id)
		if err != nil {
			return err
		}
		_, _, err = s.provisionActiveReceiver(txCtx, a.ID, a.AppHashHex, OwnerPaymentOrder, order.ID)
		return err
	})
	if err != nil {
		return PaymentOrderView{}, err
	}
	return s.buildOrderView(ctx, a, order)
}

func (s *Service) GetPaymentOrder(ctx context.Context, a store.Application, orderID string) (PaymentOrderView, error) {
	order, err := s.store.Read(ctx).GetPaymentOrderByID(ctx, orderID)
	if err != nil || order.AppID != a.ID {
		return PaymentOrderView{}, kit.NotFound("Payment order not found")
	}
	return s.buildOrderView(ctx, a, order)
}

func (s *Service) CancelPaymentOrder(ctx context.Context, a store.Application, orderID string) (PaymentOrderView, error) {
	order, err := s.store.Read(ctx).GetPaymentOrderByID(ctx, orderID)
	if err != nil || order.AppID != a.ID {
		return PaymentOrderView{}, kit.NotFound("Payment order not found")
	}
	if order.Status != OrderStatusOpen {
		return PaymentOrderView{}, kit.Conflict("order_not_open", "Only open orders can be cancelled")
	}
	if order.PaidMicroUsd > 0 {
		return PaymentOrderView{}, kit.Conflict("order_partially_paid", "Cannot cancel an order that has already received confirmed on-chain funds")
	}
	n, err := s.store.Write(ctx).CancelPaymentOrder(ctx, store.CancelPaymentOrderParams{
		UpdatedAt: kit.NowUTC(),
		ID:        order.ID,
	})
	if err != nil {
		return PaymentOrderView{}, err
	}
	if n == 0 {
		return PaymentOrderView{}, kit.Conflict("order_state_changed", "Order cannot be cancelled (status changed or partial funds arrived)")
	}
	updated, err := s.store.Read(ctx).GetPaymentOrderByID(ctx, order.ID)
	if err != nil {
		return PaymentOrderView{}, err
	}
	return s.buildOrderView(ctx, a, updated)
}

func (s *Service) buildOrderView(ctx context.Context, a store.Application, order store.PaymentOrder) (PaymentOrderView, error) {
	q := s.store.Read(ctx)
	var addr string
	if active, err := q.GetActiveReceiverByOwner(ctx, store.GetActiveReceiverByOwnerParams{
		OwnerKind: OwnerPaymentOrder,
		OwnerID:   order.ID,
	}); err == nil {
		addr = kit.EIP55Checksum(active.Address)
	} else if !store.IsNotFound(err) {
		return PaymentOrderView{}, err
	}
	pend, err := q.ListPendingTransfersByOwner(ctx, store.ListPendingTransfersByOwnerParams{
		OwnerKind: OwnerPaymentOrder,
		OwnerID:   order.ID,
	})
	if err != nil {
		return PaymentOrderView{}, err
	}
	txs, err := q.ListTransfersByOwner(ctx, store.ListTransfersByOwnerParams{
		OwnerKind: OwnerPaymentOrder,
		OwnerID:   order.ID,
		Limit:     20,
	})
	if err != nil {
		return PaymentOrderView{}, err
	}
	chains, err := s.PublicChains(ctx)
	if err != nil {
		return PaymentOrderView{}, err
	}
	if order.Status != OrderStatusOpen || orderExpired(order) || addr == "" || len(chains) == 0 || a.Status != "active" {
		addr = ""
		chains = []PublicChainOption{}
	}
	rem := max(order.AmountMicroUsd-order.PaidMicroUsd, 0)
	if order.Status == OrderStatusPaid {
		rem = 0
	}
	var checkoutURL string
	if a.HostedCheckoutEnabled == 1 && s.cfg.PublicOrigin != "" {
		checkoutURL = s.cfg.PublicOrigin + "/pay/" + order.PublicToken
	}
	return PaymentOrderView{
		ID:                order.ID,
		AppID:             order.AppID,
		ExternalOrderID:   order.ExternalOrderID,
		Metadata:          kit.ParseMetadata(order.MetadataJson),
		Status:            order.Status,
		Address:           addr,
		AmountMicroUSD:    order.AmountMicroUsd,
		AmountUSD:         kit.FormatMicroUSD(order.AmountMicroUsd),
		PaidMicroUSD:      order.PaidMicroUsd,
		PaidUSD:           kit.FormatMicroUSD(order.PaidMicroUsd),
		RemainingMicroUSD: rem,
		RemainingUSD:      kit.FormatMicroUSD(rem),
		ToleranceMicroUSD: order.ToleranceMicroUsd,
		CheckoutURL:       checkoutURL,
		RedirectURL:       order.RedirectUrl,
		PayerEmail:        order.PayerEmail,
		PayerNote:         order.PayerNote,
		ExpiresAt:         order.ExpiresAt,
		PaidAt:            order.PaidAt,
		PendingTransfers:  toPendingTransferViews(pend),
		Transfers:         toTransferViews(txs),
		Chains:            chains,
		CreatedAt:         order.CreatedAt,
	}, nil
}

func (s *Service) GetPublicCheckout(ctx context.Context, publicToken string) (PublicCheckoutView, error) {
	q := s.store.Read(ctx)
	order, err := q.GetPaymentOrderByPublicToken(ctx, strings.TrimSpace(publicToken))
	if err != nil {
		if store.IsNotFound(err) {
			return PublicCheckoutView{}, kit.NotFound("Payment checkout session not found")
		}
		return PublicCheckoutView{}, err
	}
	a, err := q.GetApplicationByID(ctx, order.AppID)
	if err != nil || a.Status != "active" || a.HostedCheckoutEnabled == 0 {
		return PublicCheckoutView{}, kit.NotFound("Hosted checkout is unavailable for this payment")
	}
	ov, err := s.buildOrderView(ctx, a, order)
	if err != nil {
		return PublicCheckoutView{}, err
	}
	expired := order.Status == OrderStatusOpen && orderExpired(order)
	brand := a.BrandName
	if brand == "" {
		brand = a.Name
	}
	progress := make([]CheckoutProgress, 0, len(ov.PendingTransfers))
	for _, p := range ov.PendingTransfers {
		progress = append(progress, CheckoutProgress{TxHash: p.TxHash, LogIndex: p.LogIndex, ChainCode: p.ChainCode, Confirmations: p.Confirmations, MinConfirmations: p.MinConfirmations})
	}
	return PublicCheckoutView{
		Simulation:       s.cfg.DevMode,
		OrderID:          order.ID,
		BrandName:        brand,
		BrandLogoURL:     a.BrandLogoUrl,
		Status:           order.Status,
		Expired:          expired,
		Address:          ov.Address,
		AmountUSD:        ov.AmountUSD,
		PaidUSD:          ov.PaidUSD,
		RemainingUSD:     ov.RemainingUSD,
		RedirectURL:      ov.RedirectURL,
		ExpiresAt:        order.ExpiresAt,
		PaidAt:           order.PaidAt,
		PendingTransfers: progress,
		Chains:           ov.Chains,
	}, nil
}

type CreateLinkInput struct {
	Slug           string
	Title          string
	Description    string
	AmountUSD      string
	CollectEmail   bool
	CollectNote    bool
	RedirectURL    string
	ExpiresMinutes int
}

func (s *Service) CreatePaymentLink(ctx context.Context, actor, clientIP, appID string, in CreateLinkInput) (PaymentLinkView, error) {
	slug := strings.ToLower(strings.TrimSpace(in.Slug))
	if !reSlug.MatchString(slug) {
		return PaymentLinkView{}, kit.BadRequest("invalid_slug", "slug must be 3–64 lowercase alphanumeric or hyphen chars", "slug")
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return PaymentLinkView{}, kit.BadRequest("invalid_title", "title is required", "title")
	}
	var amtPtr *int64
	if strings.TrimSpace(in.AmountUSD) != "" {
		v, err := kit.ParseUSDToMicro(in.AmountUSD)
		if err != nil || v <= 0 {
			return PaymentLinkView{}, kit.BadRequest("invalid_amount", "amount_usd must be a positive USD value", "amount_usd")
		}
		amtPtr = &v
	}
	if err := kit.ValidateRedirectURL(in.RedirectURL, s.cfg.DevMode); err != nil {
		return PaymentLinkView{}, kit.BadRequest("invalid_redirect_url", err.Error(), "redirect_url")
	}
	expMin := in.ExpiresMinutes
	if expMin <= 0 {
		expMin = 60
	}
	if expMin < 5 || expMin > 1440 {
		return PaymentLinkView{}, kit.BadRequest("invalid_expires_minutes", "expires_minutes must be between 5 and 1440", "expires_minutes")
	}

	var lnk store.PaymentLink
	err := s.store.WithinTx(ctx, func(txCtx context.Context) error {
		q := s.store.Write(txCtx)
		now := kit.NowUTC()
		id := kit.NewID("lnk")
		if err := q.CreatePaymentLink(txCtx, store.CreatePaymentLinkParams{
			ID:             id,
			AppID:          appID,
			Slug:           slug,
			Title:          title,
			Description:    strings.TrimSpace(in.Description),
			AmountMicroUsd: amtPtr,
			CollectEmail:   b2i(in.CollectEmail),
			CollectNote:    b2i(in.CollectNote),
			RedirectUrl:    strings.TrimSpace(in.RedirectURL),
			ExpiresMinutes: int64(expMin),
			Active:         1,
			CreatedAt:      now,
			UpdatedAt:      now,
		}); err != nil {
			if store.IsUniqueViolation(err) {
				return kit.Conflict("slug_exists", "A payment link with this slug already exists")
			}
			return err
		}
		if actor != "" {
			if err := s.store.AppendAudit(txCtx, actor, "payment_links.create", "payment_link", id, map[string]any{
				"app_id": appID,
				"slug":   slug,
			}, clientIP); err != nil {
				return err
			}
		}
		var gErr error
		lnk, gErr = q.GetPaymentLinkByID(txCtx, id)
		return gErr
	})
	if err != nil {
		return PaymentLinkView{}, err
	}
	return s.toPaymentLinkView(lnk), nil
}

func (s *Service) ListPaymentLinks(ctx context.Context, appID string, limit int) ([]PaymentLinkView, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := s.store.Read(ctx).ListPaymentLinks(ctx, store.ListPaymentLinksParams{
		AppID:  appID,
		LimitN: int64(limit),
	})
	if err != nil {
		return nil, err
	}
	out := make([]PaymentLinkView, 0, len(rows))
	for _, r := range rows {
		out = append(out, s.toPaymentLinkView(r))
	}
	return out, nil
}

func (s *Service) TogglePaymentLink(ctx context.Context, actor, clientIP, linkID string, active bool) error {
	return s.store.WithinTx(ctx, func(txCtx context.Context) error {
		n, err := s.store.Write(txCtx).UpdatePaymentLinkActive(txCtx, store.UpdatePaymentLinkActiveParams{
			Active:    b2i(active),
			UpdatedAt: kit.NowUTC(),
			ID:        linkID,
		})
		if err != nil {
			return err
		}
		if n == 0 {
			return kit.NotFound("Payment link not found")
		}
		return s.store.AppendAudit(txCtx, actor, "payment_links.toggle", "payment_link", linkID, map[string]any{
			"active": active,
		}, clientIP)
	})
}

func (s *Service) GetPublicLink(ctx context.Context, slug string) (PublicLinkView, error) {
	q := s.store.Read(ctx)
	lnk, err := q.GetPaymentLinkBySlug(ctx, strings.ToLower(strings.TrimSpace(slug)))
	if err != nil || lnk.Active == 0 {
		return PublicLinkView{}, kit.NotFound("Payment link not found")
	}
	a, err := q.GetApplicationByID(ctx, lnk.AppID)
	if err != nil || a.Status != "active" || a.HostedCheckoutEnabled == 0 {
		return PublicLinkView{}, kit.NotFound("Payment link is unavailable")
	}
	brand := a.BrandName
	if brand == "" {
		brand = a.Name
	}
	v := PublicLinkView{
		Simulation: s.cfg.DevMode, Slug: lnk.Slug,
		BrandName:    brand,
		BrandLogoURL: a.BrandLogoUrl,
		Title:        lnk.Title,
		Description:  lnk.Description,
		CollectEmail: lnk.CollectEmail == 1,
		CollectNote:  lnk.CollectNote == 1,
	}
	if lnk.AmountMicroUsd != nil {
		v.FixedAmount = true
		v.AmountUSD = kit.FormatMicroUSD(*lnk.AmountMicroUsd)
	}
	return v, nil
}

func (s *Service) CreateOrderFromLink(ctx context.Context, slug, customAmountUSD, email, note string) (PaymentOrderView, string, error) {
	q := s.store.Read(ctx)
	lnk, err := q.GetPaymentLinkBySlug(ctx, strings.ToLower(strings.TrimSpace(slug)))
	if err != nil || lnk.Active == 0 {
		return PaymentOrderView{}, "", kit.NotFound("Payment link not found")
	}
	a, err := q.GetApplicationByID(ctx, lnk.AppID)
	if err != nil || a.Status != "active" || a.HostedCheckoutEnabled == 0 {
		return PaymentOrderView{}, "", kit.NotFound("Payment link is unavailable")
	}
	var amtMicro int64
	if lnk.AmountMicroUsd != nil {
		amtMicro = *lnk.AmountMicroUsd
	} else {
		parsed, err := kit.ParseUSDToMicro(customAmountUSD)
		if err != nil || parsed <= 0 {
			return PaymentOrderView{}, "", kit.BadRequest("invalid_amount", "Please enter a valid positive USD amount", "amount_usd")
		}
		amtMicro = parsed
	}
	if lnk.CollectEmail == 1 && strings.TrimSpace(email) == "" {
		return PaymentOrderView{}, "", kit.BadRequest("missing_email", "Email is required for this payment link", "email")
	}
	lnkID := lnk.ID
	ov, err := s.CreatePaymentOrder(ctx, a, CreateOrderInput{
		ExternalOrderID: "lnk_" + kit.NewID("ord"),
		AmountUSD:       kit.FormatMicroUSD(amtMicro),
		RedirectURL:     lnk.RedirectUrl,
		ExpiresMinutes:  int(lnk.ExpiresMinutes),
		PayerEmail:      email,
		PayerNote:       note,
		PaymentLinkID:   &lnkID,
	})
	if err != nil {
		return PaymentOrderView{}, "", err
	}
	orderRow, err := s.store.Read(ctx).GetPaymentOrderByID(ctx, ov.ID)
	if err != nil {
		return PaymentOrderView{}, "", err
	}
	return ov, orderRow.PublicToken, nil
}

func (s *Service) ListAppTransfers(ctx context.Context, appID, cursor string, limit int) (TransferPageView, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	var curAt, curID string
	if cursor != "" {
		if a, id, ok := store.DecodeCursor(cursor); ok {
			curAt, curID = a, id
		}
	}
	rows, err := s.store.Read(ctx).ListTransfersByAppCursor(ctx, store.ListTransfersByAppCursorParams{
		AppID:    appID,
		CursorAt: curAt,
		CursorID: curID,
		LimitN:   int64(limit + 1),
	})
	if err != nil {
		return TransferPageView{}, err
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	var next string
	if hasMore && len(rows) > 0 {
		last := rows[len(rows)-1]
		next = store.EncodeCursor(last.CreatedAt, last.ID)
	}
	return TransferPageView{Data: toTransferViews(rows), NextCursor: next, HasMore: hasMore}, nil
}

func (s *Service) ListAdminOrders(ctx context.Context, appID, status, query, cursor string, limit int) (AdminOrderPageView, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	var curAt, curID string
	if cursor != "" {
		if a, id, ok := store.DecodeCursor(cursor); ok {
			curAt, curID = a, id
		}
	}
	rows, err := s.store.Read(ctx).ListPaymentOrdersCursor(ctx, store.ListPaymentOrdersCursorParams{
		AppID:    strings.TrimSpace(appID),
		Status:   strings.ToLower(strings.TrimSpace(status)),
		Query:    strings.TrimSpace(query),
		CursorAt: curAt,
		CursorID: curID,
		LimitN:   int64(limit + 1),
	})
	if err != nil {
		return AdminOrderPageView{}, err
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	var next string
	if hasMore && len(rows) > 0 {
		last := rows[len(rows)-1]
		next = store.EncodeCursor(last.CreatedAt, last.ID)
	}
	out := make([]AdminOrderView, 0, len(rows))
	for _, r := range rows {
		out = append(out, s.toAdminOrderView(r))
	}
	return AdminOrderPageView{Data: out, NextCursor: next, HasMore: hasMore}, nil
}

func (s *Service) ListAdminDepositAccounts(ctx context.Context, appID, query, cursor string, limit int) (AdminDepositAccountPageView, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	var curAt, curID string
	if cursor != "" {
		if a, id, ok := store.DecodeCursor(cursor); ok {
			curAt, curID = a, id
		}
	}
	rows, err := s.store.Read(ctx).ListDepositAccountsAdminCursor(ctx, store.ListDepositAccountsAdminCursorParams{
		AppID:    strings.TrimSpace(appID),
		Query:    strings.TrimSpace(query),
		CursorAt: curAt,
		CursorID: curID,
		LimitN:   int64(limit + 1),
	})
	if err != nil {
		return AdminDepositAccountPageView{}, err
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	var next string
	if hasMore && len(rows) > 0 {
		last := rows[len(rows)-1]
		next = store.EncodeCursor(last.CreatedAt, last.ID)
	}
	out := make([]AdminDepositAccountView, 0, len(rows))
	for _, r := range rows {
		addr := r.ActiveAddress
		if addr != "" {
			addr = kit.EIP55Checksum(addr)
		}
		out = append(out, AdminDepositAccountView{
			ID:               r.ID,
			AppID:            r.AppID,
			AppName:          r.AppName,
			ExternalUserID:   r.ExternalUserID,
			Metadata:         kit.ParseMetadata(r.MetadataJson),
			ActiveAddress:    addr,
			QuarantinedCount: r.QuarantinedCount,
			CreditedMicroUSD: r.CreditedMicroUsd,
			CreditedUSD:      kit.FormatMicroUSD(r.CreditedMicroUsd),
			CreatedAt:        r.CreatedAt,
			UpdatedAt:        r.UpdatedAt,
		})
	}
	return AdminDepositAccountPageView{Data: out, NextCursor: next, HasMore: hasMore}, nil
}

func (s *Service) ListReceiversForOwner(ctx context.Context, ownerKind, ownerID string) ([]ReceiverAddressView, error) {
	rows, err := s.store.Read(ctx).ListReceiversByOwner(ctx, store.ListReceiversByOwnerParams{
		OwnerKind: ownerKind,
		OwnerID:   ownerID,
	})
	if err != nil {
		return nil, err
	}
	out := make([]ReceiverAddressView, 0, len(rows))
	for _, r := range rows {
		out = append(out, toReceiverView(r))
	}
	return out, nil
}

// ExpireStaleOrders closes zero-paid open orders past expires_at and emits `order.expired` webhooks atomically.
func (s *Service) ExpireStaleOrders(ctx context.Context) error {
	now := kit.NowUTC()
	due, err := s.store.Read(ctx).ListExpiredOpenOrders(ctx, store.ListExpiredOpenOrdersParams{
		ExpiresAt: now,
		Limit:     100,
	})
	if err != nil || len(due) == 0 {
		return err
	}
	for _, ord := range due {
		if err := s.store.WithinTx(ctx, func(txCtx context.Context) error {
			q := s.store.Write(txCtx)
			n, err := q.CloseExpiredOpenOrder(txCtx, store.CloseExpiredOpenOrderParams{
				UpdatedAt: now,
				ID:        ord.ID,
			})
			if err != nil || n == 0 {
				return err
			}
			return enqueueWebhookEventTx(txCtx, q, ord.AppID, "evt_ord_exp_"+ord.ID, EventOrderExpired, OrderEventData{
				OrderID:           ord.ID,
				ExternalOrderID:   ord.ExternalOrderID,
				Status:            OrderStatusClosed,
				Metadata:          kit.ParseMetadata(ord.MetadataJson),
				AmountMicroUSD:    ord.AmountMicroUsd,
				AmountUSD:         kit.FormatMicroUSD(ord.AmountMicroUsd),
				PaidMicroUSD:      ord.PaidMicroUsd,
				PaidUSD:           kit.FormatMicroUSD(ord.PaidMicroUsd),
				RemainingMicroUSD: ord.AmountMicroUsd,
				RemainingUSD:      kit.FormatMicroUSD(ord.AmountMicroUsd),
			})
		}); err != nil {
			return err
		}
	}
	return nil
}

// AdminForceMarkPaid completes an open order that already received partial on-chain funds.
func (s *Service) AdminForceMarkPaid(ctx context.Context, actor, clientIP, orderID, note string) (AdminOrderView, error) {
	note = strings.TrimSpace(note)
	if note == "" {
		return AdminOrderView{}, kit.BadRequest("missing_note", "Audit note is required to mark an order paid", "note")
	}
	var updated store.PaymentOrder
	err := s.store.WithinTx(ctx, func(txCtx context.Context) error {
		q := s.store.Write(txCtx)
		ord, err := q.GetPaymentOrderByID(txCtx, orderID)
		if err != nil {
			if store.IsNotFound(err) {
				return kit.NotFound("Payment order not found")
			}
			return err
		}
		if ord.Status != OrderStatusOpen {
			return kit.Conflict("order_not_open", "Only open orders can be marked paid")
		}
		if ord.PaidMicroUsd <= 0 {
			return kit.BadRequest("no_payment_received", "Order has zero confirmed on-chain payment; cannot force-complete without incoming funds")
		}
		now := kit.NowUTC()
		n, err := q.ForceMarkOrderPaid(txCtx, store.ForceMarkOrderPaidParams{
			PaidAt:    &now,
			UpdatedAt: now,
			ID:        ord.ID,
		})
		if err != nil || n == 0 {
			return kit.Conflict("order_state_changed", "Order state changed concurrently")
		}
		updated, err = q.GetPaymentOrderByID(txCtx, ord.ID)
		if err != nil {
			return err
		}
		if err := enqueueManualPayment(txCtx, q, updated); err != nil {
			return err
		}
		return s.store.AppendAudit(txCtx, actor, "orders.force_mark_paid", "payment_order", updated.ID, map[string]any{
			"amount_micro_usd": updated.AmountMicroUsd,
			"paid_micro_usd":   updated.PaidMicroUsd,
			"shortfall_usd":    kit.FormatMicroUSD(max(updated.AmountMicroUsd-updated.PaidMicroUsd, 0)),
			"note":             note,
		}, clientIP)
	})
	if err != nil {
		return AdminOrderView{}, err
	}
	return s.toAdminOrderView(updated), nil
}

func (s *Service) toPaymentLinkView(l store.PaymentLink) PaymentLinkView {
	amtUSD := ""
	if l.AmountMicroUsd != nil {
		amtUSD = kit.FormatMicroUSD(*l.AmountMicroUsd)
	}
	return PaymentLinkView{
		ID:             l.ID,
		AppID:          l.AppID,
		Slug:           l.Slug,
		Title:          l.Title,
		Description:    l.Description,
		URL:            s.cfg.PublicOrigin + "/l/" + l.Slug,
		AmountMicroUSD: l.AmountMicroUsd,
		AmountUSD:      amtUSD,
		CollectEmail:   l.CollectEmail == 1,
		CollectNote:    l.CollectNote == 1,
		RedirectURL:    l.RedirectUrl,
		ExpiresMinutes: l.ExpiresMinutes,
		Active:         l.Active == 1,
		CreatedAt:      l.CreatedAt,
		UpdatedAt:      l.UpdatedAt,
	}
}

func (s *Service) toAdminOrderView(o store.PaymentOrder) AdminOrderView {
	checkoutURL := ""
	if s.cfg.PublicOrigin != "" {
		checkoutURL = s.cfg.PublicOrigin + "/pay/" + o.PublicToken
	}
	return AdminOrderView{
		ClosedReason:      o.ClosedReason,
		ID:                o.ID,
		AppID:             o.AppID,
		ExternalOrderID:   o.ExternalOrderID,
		CheckoutURL:       checkoutURL,
		PaymentLinkID:     o.PaymentLinkID,
		PayerEmail:        o.PayerEmail,
		PayerNote:         o.PayerNote,
		Metadata:          kit.ParseMetadata(o.MetadataJson),
		AmountMicroUSD:    o.AmountMicroUsd,
		AmountUSD:         kit.FormatMicroUSD(o.AmountMicroUsd),
		PaidMicroUSD:      o.PaidMicroUsd,
		PaidUSD:           kit.FormatMicroUSD(o.PaidMicroUsd),
		ToleranceMicroUSD: o.ToleranceMicroUsd,
		RedirectURL:       o.RedirectUrl,
		ExpiresAt:         o.ExpiresAt,
		Status:            o.Status,
		PaidAt:            o.PaidAt,
		CreatedAt:         o.CreatedAt,
		UpdatedAt:         o.UpdatedAt,
	}
}

func orderExpired(order store.PaymentOrder) bool {
	expiry, err := time.Parse(time.RFC3339, order.ExpiresAt)
	return err != nil || !time.Now().Before(expiry)
}

func (s *Service) requireCollection(ctx context.Context) error {
	chains, err := s.PublicChains(ctx)
	if err != nil {
		return err
	}
	if len(chains) == 0 {
		return kit.ServiceUnavailable("collection_unavailable", "Payments are temporarily unavailable", 60)
	}
	return nil
}

func enqueueManualPayment(txCtx context.Context, q *store.Queries, updated store.PaymentOrder) error {
	return enqueueWebhookEventTx(txCtx, q, updated.AppID, "evt_ord_paid_"+updated.ID, EventOrderPaid, OrderEventData{
		OrderID:           updated.ID,
		ExternalOrderID:   updated.ExternalOrderID,
		Status:            updated.Status,
		Metadata:          kit.ParseMetadata(updated.MetadataJson),
		AmountMicroUSD:    updated.AmountMicroUsd,
		AmountUSD:         kit.FormatMicroUSD(updated.AmountMicroUsd),
		PaidMicroUSD:      updated.PaidMicroUsd,
		PaidUSD:           kit.FormatMicroUSD(updated.PaidMicroUsd),
		RemainingMicroUSD: 0,
		RemainingUSD:      "0.00",
		ManuallyCompleted: true,
	})
}

// GetClosedOrderLateReview loads the closed order details and ALL eligible clean pending late transfers
// for that order (not limited to the currently loaded compliance table page).
func (s *Service) GetClosedOrderLateReview(ctx context.Context, orderID string) (ClosedOrderLateReviewView, error) {
	q := s.store.Read(ctx)
	ord, err := q.GetPaymentOrderByID(ctx, orderID)
	if err != nil {
		if store.IsNotFound(err) {
			return ClosedOrderLateReviewView{}, kit.NotFound("Payment order not found")
		}
		return ClosedOrderLateReviewView{}, err
	}
	rows, err := q.ListTransfersByOwner(ctx, store.ListTransfersByOwnerParams{
		OwnerKind: OwnerPaymentOrder,
		OwnerID:   ord.ID,
		Limit:     200,
	})
	if err != nil {
		return ClosedOrderLateReviewView{}, err
	}
	receivers := make(map[string]bool)
	eligible := make([]TransferView, 0, len(rows))
	for _, t := range rows {
		if t.Status != TransferStatusManualReview || t.KytStatus != KYTStatusClean || t.AmountMicroUsd <= 0 {
			continue
		}
		quarantined, seen := receivers[t.ReceiverID]
		if !seen {
			rcv, err := q.GetReceiverAddressByID(ctx, t.ReceiverID)
			if err != nil {
				return ClosedOrderLateReviewView{}, err
			}
			quarantined = rcv.QuarantinedAt != nil
			receivers[t.ReceiverID] = quarantined
		}
		if quarantined {
			continue
		}
		tv := toTransferView(t)
		tv.CanApprove = true
		tv.ClosedOrder = ord.Status == OrderStatusClosed
		eligible = append(eligible, tv)
	}
	return ClosedOrderLateReviewView{
		Order:     s.toAdminOrderView(ord),
		Transfers: eligible,
	}, nil
}

// ResolveClosedOrder applies exactly the reviewed set. New arrivals cannot be accepted implicitly.
func (s *Service) ResolveClosedOrder(ctx context.Context, actor, ip, id, action, note string, ids []string) error {
	note = strings.TrimSpace(note)
	if note == "" || len(ids) == 0 || (action != "fulfill" && action != "recover") {
		return kit.BadRequest("invalid_resolution", "Select transfers, an action and an audit note")
	}
	return s.store.WithinTx(ctx, func(ctx context.Context) error {
		q := s.store.Write(ctx)
		o, err := q.GetPaymentOrderByID(ctx, id)
		if err != nil {
			return err
		}
		if o.Status != OrderStatusClosed {
			return kit.Conflict("order_not_closed", "Order is no longer closed")
		}
		now := kit.NowUTC()
		var amount int64
		for _, transferID := range ids {
			t, err := q.GetTransferByID(ctx, transferID)
			if err != nil {
				return err
			}
			if t.OwnerKind != OwnerPaymentOrder || t.OwnerID != id || t.AppID != o.AppID || t.Status != TransferStatusManualReview || t.KytStatus != KYTStatusClean || t.AmountMicroUsd <= 0 || t.AmountMicroUsd > math.MaxInt64-amount {
				return kit.Conflict("invalid_transfer", "Only clean pending reviews for this order are eligible")
			}
			if err := ensureChainActive(ctx, q, t.ChainCode); err != nil {
				return err
			}
			r, err := q.GetReceiverAddressByID(ctx, t.ReceiverID)
			if err != nil {
				return err
			}
			if r.QuarantinedAt != nil {
				return kit.Conflict("review_blocked", "Receiver is quarantined")
			}
			amount += t.AmountMicroUsd
			var n int64
			if action == "fulfill" {
				n, err = q.ApproveManualTransfer(ctx, store.ApproveManualTransferParams{ID: t.ID, ReviewedBy: actor, ReviewNote: note, CreditedAt: &now, UpdatedAt: now})
			} else {
				n, err = q.RecoverLateTransfer(ctx, store.RecoverLateTransferParams{ID: t.ID, ReviewedBy: actor, ReviewNote: note, UpdatedAt: now})
			}
			if err != nil {
				return err
			}
			if n != 1 {
				return kit.Conflict("review_changed", "Transfer state changed")
			}
		}
		if action == "fulfill" {
			paid, err := q.SettleClosedOrder(ctx, store.SettleClosedOrderParams{ID: id, Amount: amount, PaidAt: &now, UpdatedAt: now})
			if store.IsNotFound(err) {
				return kit.Conflict("insufficient_payment", "Selected transfers must cover the order including tolerance")
			}
			if err != nil {
				return err
			}
			if err := enqueueManualPayment(ctx, q, paid); err != nil {
				return err
			}
		}
		return s.store.AppendAudit(ctx, actor, "orders."+action, "payment_order", id, map[string]any{"closed_reason": o.ClosedReason, "amount_micro_usd": amount, "transfers": ids, "note": note}, ip)
	})
}
