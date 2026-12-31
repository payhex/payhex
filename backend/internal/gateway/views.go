package gateway

// Canonical JSON-safe DTOs returned across API boundaries and OpenAPI 3.1 contracts.
// Internal SQLite rows (store.*) and secrets (api_key_hash, webhook_secret_enc, salt_hex)
// NEVER cross out of gateway into HTTP responses.

type ApplicationView struct {
	ID                         string   `json:"id"`
	AppHashHex                 string   `json:"app_hash_hex"`
	Name                       string   `json:"name"`
	BrandName                  string   `json:"brand_name"`
	BrandAccent                string   `json:"brand_accent"`
	BrandLogoURL               string   `json:"brand_logo_url,omitempty"`
	HostedCheckoutEnabled      bool     `json:"hosted_checkout_enabled"`
	APIKeyPrefix               string   `json:"api_key_prefix"`
	WebhookURL                 string   `json:"webhook_url"`
	WebhookRotationGraceActive bool     `json:"webhook_rotation_grace_active"`
	IPAllowlist                []string `json:"ip_allowlist"`
	MinDepositMicroUSD         int64    `json:"min_deposit_micro_usd"`
	MinDepositUSD              string   `json:"min_deposit_usd"`
	OrderToleranceMicroUSD     int64    `json:"order_tolerance_micro_usd"`
	OrderToleranceUSD          string   `json:"order_tolerance_usd"`
	AutoRotateOnQuarantine     bool     `json:"auto_rotate_on_quarantine"`
	Status                     string   `json:"status"`
	CreatedAt                  string   `json:"created_at"`
	UpdatedAt                  string   `json:"updated_at"`
}

type CreatedApp struct {
	App           ApplicationView `json:"app"`
	APIKey        string          `json:"api_key"`
	WebhookSecret string          `json:"webhook_secret"`
}

type AppChainVaultView struct {
	ChainCode    string `json:"chain_code"`
	DisplayName  string `json:"display_name"`
	VaultAddress string `json:"vault_address"`
	IsOverride   bool   `json:"is_override"`
	ExplorerURL  string `json:"explorer_url,omitempty"`
	Error        string `json:"error,omitempty"`
}

type PublicChainOption struct {
	Code                string         `json:"code"`
	ChainID             uint64         `json:"chain_id"`
	DisplayName         string         `json:"display_name"`
	NetworkStandard     string         `json:"network_standard"`
	ExchangeNetworkHint string         `json:"exchange_network_hint"`
	EstimatedArrival    string         `json:"estimated_arrival"`
	Recommended         bool           `json:"recommended"`
	ExplorerBaseURL     string         `json:"explorer_base_url"`
	MinConfirmations    int64          `json:"min_confirmations"`
	Tokens              []EVMTokenSpec `json:"tokens"`
}

type PendingTransferView struct {
	ID               string `json:"id"`
	ChainCode        string `json:"chain_code"`
	TxHash           string `json:"tx_hash"`
	LogIndex         int64  `json:"log_index"`
	ReceiverID       string `json:"receiver_id"`
	OwnerKind        string `json:"owner_kind"`
	OwnerID          string `json:"owner_id"`
	TokenSymbol      string `json:"token_symbol"`
	TokenContract    string `json:"token_contract"`
	FromAddress      string `json:"from_address"`
	ToAddress        string `json:"to_address"`
	BlockNumber      int64  `json:"block_number"`
	Confirmations    int64  `json:"confirmations"`
	MinConfirmations int64  `json:"min_confirmations"`
	RawAmount        string `json:"raw_amount"`
	AmountMicroUSD   int64  `json:"amount_micro_usd"`
	AmountUSD        string `json:"amount_usd"`
	DetectedAt       string `json:"detected_at"`
	UpdatedAt        string `json:"updated_at"`
}

type TransferView struct {
	ClosedOrder    bool    `json:"closed_order,omitempty"`
	CanApprove     bool    `json:"can_approve,omitempty"`
	ID             string  `json:"id"`
	AppID          string  `json:"app_id"`
	ReceiverID     string  `json:"receiver_id"`
	OwnerKind      string  `json:"owner_kind"`
	OwnerID        string  `json:"owner_id"`
	ChainCode      string  `json:"chain_code"`
	TokenSymbol    string  `json:"token_symbol"`
	TokenContract  string  `json:"token_contract"`
	TxHash         string  `json:"tx_hash"`
	LogIndex       int64   `json:"log_index"`
	FromAddress    string  `json:"from_address"`
	ToAddress      string  `json:"to_address"`
	BlockNumber    int64   `json:"block_number"`
	BlockHash      string  `json:"block_hash"`
	Confirmations  int64   `json:"confirmations"`
	RawAmount      string  `json:"raw_amount"`
	AmountMicroUSD int64   `json:"amount_micro_usd"`
	AmountUSD      string  `json:"amount_usd"`
	KytStatus      string  `json:"kyt_status"`
	KytSummary     string  `json:"kyt_summary"`
	KytDetailJSON  string  `json:"kyt_detail_json"`
	Status         string  `json:"status"`
	ManualReason   string  `json:"manual_reason"`
	ReviewedBy     string  `json:"reviewed_by"`
	ReviewNote     string  `json:"review_note"`
	CreditedAt     *string `json:"credited_at,omitempty"`
	SweptAt        *string `json:"swept_at,omitempty"`
	SweepBatchID   *string `json:"sweep_batch_id,omitempty"`
	SweptTxHash    string  `json:"swept_tx_hash"`
	CreatedAt      string  `json:"created_at"`
	UpdatedAt      string  `json:"updated_at"`
}

type DepositAccountView struct {
	ID                  string                `json:"id"`
	AppID               string                `json:"app_id"`
	ExternalUserID      string                `json:"external_user_id"`
	Metadata            map[string]string     `json:"metadata"`
	Address             string                `json:"address"`
	QuarantinedPrevious bool                  `json:"quarantined_previous"`
	CreditedMicroUSD    int64                 `json:"credited_micro_usd"`
	CreditedUSD         string                `json:"credited_usd"`
	PendingTransfers    []PendingTransferView `json:"pending_transfers"`
	Chains              []PublicChainOption   `json:"chains"`
	CreatedAt           string                `json:"created_at"`
}

type AdminDepositAccountView struct {
	ID               string            `json:"id"`
	AppID            string            `json:"app_id"`
	AppName          string            `json:"app_name"`
	ExternalUserID   string            `json:"external_user_id"`
	Metadata         map[string]string `json:"metadata"`
	ActiveAddress    string            `json:"active_address"`
	QuarantinedCount int64             `json:"quarantined_count"`
	CreditedMicroUSD int64             `json:"credited_micro_usd"`
	CreditedUSD      string            `json:"credited_usd"`
	CreatedAt        string            `json:"created_at"`
	UpdatedAt        string            `json:"updated_at"`
}

type PaymentOrderView struct {
	ID                string                `json:"id"`
	AppID             string                `json:"app_id"`
	ExternalOrderID   string                `json:"external_order_id"`
	Metadata          map[string]string     `json:"metadata"`
	Status            string                `json:"status"`
	Address           string                `json:"address"`
	AmountMicroUSD    int64                 `json:"amount_micro_usd"`
	AmountUSD         string                `json:"amount_usd"`
	PaidMicroUSD      int64                 `json:"paid_micro_usd"`
	PaidUSD           string                `json:"paid_usd"`
	RemainingMicroUSD int64                 `json:"remaining_micro_usd"`
	RemainingUSD      string                `json:"remaining_usd"`
	ToleranceMicroUSD int64                 `json:"tolerance_micro_usd"`
	CheckoutURL       string                `json:"checkout_url,omitempty"`
	RedirectURL       string                `json:"redirect_url,omitempty"`
	PayerEmail        string                `json:"payer_email,omitempty"`
	PayerNote         string                `json:"payer_note,omitempty"`
	ExpiresAt         string                `json:"expires_at"`
	PaidAt            *string               `json:"paid_at,omitempty"`
	PendingTransfers  []PendingTransferView `json:"pending_transfers"`
	Transfers         []TransferView        `json:"transfers"`
	Chains            []PublicChainOption   `json:"chains"`
	CreatedAt         string                `json:"created_at"`
}

type ClosedOrderLateReviewView struct {
	Order     AdminOrderView `json:"order"`
	Transfers []TransferView `json:"transfers"`
}

type AdminOrderView struct {
	ClosedReason      string            `json:"closed_reason,omitempty"`
	ID                string            `json:"id"`
	AppID             string            `json:"app_id"`
	ExternalOrderID   string            `json:"external_order_id"`
	CheckoutURL       string            `json:"checkout_url,omitempty"`
	PaymentLinkID     *string           `json:"payment_link_id,omitempty"`
	PayerEmail        string            `json:"payer_email"`
	PayerNote         string            `json:"payer_note"`
	Metadata          map[string]string `json:"metadata"`
	AmountMicroUSD    int64             `json:"amount_micro_usd"`
	AmountUSD         string            `json:"amount_usd"`
	PaidMicroUSD      int64             `json:"paid_micro_usd"`
	PaidUSD           string            `json:"paid_usd"`
	ToleranceMicroUSD int64             `json:"tolerance_micro_usd"`
	RedirectURL       string            `json:"redirect_url"`
	ExpiresAt         string            `json:"expires_at"`
	Status            string            `json:"status"`
	PaidAt            *string           `json:"paid_at,omitempty"`
	CreatedAt         string            `json:"created_at"`
	UpdatedAt         string            `json:"updated_at"`
}

type CheckoutProgress struct {
	TxHash           string `json:"tx_hash"`
	LogIndex         int64  `json:"log_index"`
	ChainCode        string `json:"chain_code"`
	Confirmations    int64  `json:"confirmations"`
	MinConfirmations int64  `json:"min_confirmations"`
}

type PublicCheckoutView struct {
	Simulation       bool                `json:"simulation"`
	OrderID          string              `json:"order_id"`
	BrandName        string              `json:"brand_name"`
	BrandAccent      string              `json:"brand_accent"`
	BrandLogoURL     string              `json:"brand_logo_url,omitempty"`
	Status           string              `json:"status"`
	Expired          bool                `json:"expired"`
	Address          string              `json:"address"`
	AmountUSD        string              `json:"amount_usd"`
	PaidUSD          string              `json:"paid_usd"`
	RemainingUSD     string              `json:"remaining_usd"`
	RedirectURL      string              `json:"redirect_url,omitempty"`
	ExpiresAt        string              `json:"expires_at"`
	PaidAt           *string             `json:"paid_at,omitempty"`
	PendingTransfers []CheckoutProgress  `json:"pending_transfers"`
	Chains           []PublicChainOption `json:"chains"`
}

type PaymentLinkView struct {
	ID             string `json:"id"`
	AppID          string `json:"app_id"`
	Slug           string `json:"slug"`
	Title          string `json:"title"`
	Description    string `json:"description"`
	URL            string `json:"url"`
	AmountMicroUSD *int64 `json:"amount_micro_usd,omitempty"`
	AmountUSD      string `json:"amount_usd,omitempty"`
	CollectEmail   bool   `json:"collect_email"`
	CollectNote    bool   `json:"collect_note"`
	RedirectURL    string `json:"redirect_url"`
	ExpiresMinutes int64  `json:"expires_minutes"`
	Active         bool   `json:"active"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
}

type PublicLinkView struct {
	Simulation   bool   `json:"simulation"`
	Slug         string `json:"slug"`
	BrandName    string `json:"brand_name"`
	BrandAccent  string `json:"brand_accent"`
	BrandLogoURL string `json:"brand_logo_url,omitempty"`
	Title        string `json:"title"`
	Description  string `json:"description,omitempty"`
	FixedAmount  bool   `json:"fixed_amount"`
	AmountUSD    string `json:"amount_usd,omitempty"`
	CollectEmail bool   `json:"collect_email"`
	CollectNote  bool   `json:"collect_note"`
}

type ReceiverAddressView struct {
	RetiredAt        *string `json:"retired_at,omitempty"`
	ID               string  `json:"id"`
	AppID            string  `json:"app_id"`
	OwnerKind        string  `json:"owner_kind"`
	OwnerID          string  `json:"owner_id"`
	Address          string  `json:"address"`
	QuarantinedAt    *string `json:"quarantined_at,omitempty"`
	QuarantineReason string  `json:"quarantine_reason"`
	CreatedAt        string  `json:"created_at"`
	UpdatedAt        string  `json:"updated_at"`
}

type QuarantinedReceiverView struct {
	CanReplace       bool   `json:"can_replace"`
	ID               string `json:"id"`
	AppID            string `json:"app_id"`
	AppName          string `json:"app_name"`
	OwnerKind        string `json:"owner_kind"`
	OwnerID          string `json:"owner_id"`
	Address          string `json:"address"`
	QuarantineReason string `json:"quarantine_reason"`
	QuarantinedAt    string `json:"quarantined_at"`
	CreatedAt        string `json:"created_at"`
}

type SweepSummaryGroup struct {
	IncludesRecovery bool   `json:"includes_recovery"`
	AppID            string `json:"app_id"`
	AppHashHex       string `json:"app_hash_hex"`
	ChainCode        string `json:"chain_code"`
	TokenSymbol      string `json:"token_symbol"`
	TokenContract    string `json:"token_contract"`
	TransferCount    int64  `json:"transfer_count"`
	ReceiverCount    int64  `json:"receiver_count"`
	TotalMicroUSD    int64  `json:"total_micro_usd"`
	TotalUSD         string `json:"total_usd"`
	OldestCreatedAt  string `json:"oldest_created_at"`
}

type SweepSummaryView struct {
	Groups                  []SweepSummaryGroup `json:"groups"`
	QuarantinedUnsweptMicro int64               `json:"quarantined_unswept_micro_usd"`
	QuarantinedUnsweptUSD   string              `json:"quarantined_unswept_usd"`
	AutoSweepConfigured     bool                `json:"auto_sweep_configured"`
	ExecutorAddress         string              `json:"executor_address,omitempty"`
}

type SweepBatchView struct {
	OriginalTxHash string `json:"original_tx_hash,omitempty"`
	BlockNumber    int64  `json:"block_number,omitempty"`
	BlockHash      string `json:"block_hash,omitempty"`
	VoidReason     string `json:"void_reason,omitempty"`
	ID             string `json:"id"`
	AppID          string `json:"app_id"`
	ChainCode      string `json:"chain_code"`
	TokenSymbol    string `json:"token_symbol"`
	TokenContract  string `json:"token_contract"`
	VaultAddress   string `json:"vault_address"`
	Mode           string `json:"mode"`
	TxHash         string `json:"tx_hash"`
	Nonce          *int64 `json:"nonce,omitempty"`
	TotalMicroUSD  int64  `json:"total_micro_usd"`
	TotalUSD       string `json:"total_usd"`
	ItemCount      int64  `json:"item_count"`
	Status         string `json:"status"`
	NeedsAttention bool   `json:"needs_attention"`
	ErrorSummary   string `json:"error_summary"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
}

type BalanceMismatch struct {
	Address  string `json:"address"`
	Expected string `json:"expected_raw"`
	Observed string `json:"observed_raw"`
}

type OfflineBatchPlan struct {
	IncludesRecovery bool              `json:"includes_recovery"`
	Skipped          []BalanceMismatch `json:"skipped,omitempty"`
	NextReceiver     string            `json:"next_receiver,omitempty"`
	AppID            string            `json:"app_id"`
	ChainCode        string            `json:"chain_code"`
	ChainID          uint64            `json:"chain_id"`
	TokenSymbol      string            `json:"token_symbol"`
	TokenContract    string            `json:"token_contract"`
	VaultAddress     string            `json:"vault_address"`
	ReceiverCount    int               `json:"receiver_count"`
	TransferCount    int               `json:"transfer_count"`
	TotalMicroUSD    int64             `json:"total_micro_usd"`
	TotalUSD         string            `json:"total_usd"`
	Call             BatchSweepCall    `json:"call"`
	SafeTxBuilder    map[string]any    `json:"safe_tx_builder"`
}

type WebhookDeliveryView struct {
	ID             string `json:"id"`
	AppID          string `json:"app_id"`
	EventID        string `json:"event_id"`
	EventType      string `json:"event_type"`
	PayloadJSON    string `json:"payload_json"`
	Attempts       int64  `json:"attempts"`
	NextAttemptAt  string `json:"next_attempt_at"`
	LastHTTPStatus int64  `json:"last_http_status"`
	LastError      string `json:"last_error"`
	Status         string `json:"status"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
}

type TestWebhookResult struct {
	OK         bool   `json:"ok"`
	EventID    string `json:"event_id"`
	TargetURL  string `json:"target_url"`
	StatusCode int    `json:"status_code"`
	LatencyMS  int64  `json:"latency_ms"`
	Error      string `json:"error,omitempty"`
}

type ChainHealthRow struct {
	GasCheckedAt          *string `json:"gas_checked_at,omitempty"`
	Code                  string  `json:"code"`
	DisplayName           string  `json:"display_name"`
	NetworkStandard       string  `json:"network_standard"`
	NativeSymbol          string  `json:"native_symbol"`
	ExplorerBaseURL       string  `json:"explorer_base_url"`
	Enabled               bool    `json:"enabled"`
	Payable               bool    `json:"payable"`
	RPCConfigured         int     `json:"rpc_configured"`
	QuorumActive          bool    `json:"quorum_active"`
	MinConfirmations      int64   `json:"min_confirmations"`
	LastScannedBlock      int64   `json:"last_scanned_block"`
	LastScanOkAt          *string `json:"last_scan_ok_at,omitempty"`
	LastScanError         string  `json:"last_scan_error,omitempty"`
	DeployerAddress       string  `json:"deployer_address,omitempty"`
	RegistryAddress       string  `json:"registry_address,omitempty"`
	ExecutorBalanceNative string  `json:"executor_balance_native,omitempty"`
	ExecutorGasLow        bool    `json:"executor_gas_low"`
}

type OverviewView struct {
	OldestReviewAt          string           `json:"oldest_review_at,omitempty"`
	PublicOrigin            string           `json:"public_origin"`
	AutoSweepConfigured     bool             `json:"auto_sweep_configured"`
	ExecutorAddress         string           `json:"executor_address,omitempty"`
	PendingReviews          int64            `json:"pending_reviews"`
	TodayCreditedCount      int64            `json:"today_credited_count"`
	TodayCreditedMicroUSD   int64            `json:"today_credited_micro_usd"`
	TodayCreditedUSD        string           `json:"today_credited_usd"`
	UnsweptCleanMicroUSD    int64            `json:"unswept_clean_micro_usd"`
	UnsweptCleanUSD         string           `json:"unswept_clean_usd"`
	QuarantinedUnsweptMicro int64            `json:"quarantined_unswept_micro_usd"`
	QuarantinedUnsweptUSD   string           `json:"quarantined_unswept_usd"`
	QuarantinedAddresses    int64            `json:"quarantined_addresses"`
	ExhaustedWebhooks       int64            `json:"exhausted_webhooks"`
	AttentionSweeps         int64            `json:"attention_sweeps"`
	ActiveApps              int64            `json:"active_apps"`
	MaintenanceFreeze       bool             `json:"maintenance_freeze"`
	AutoSweepEnabled        bool             `json:"auto_sweep_enabled"`
	WALSizeBytes            int64            `json:"wal_size_bytes"`
	Chains                  []ChainHealthRow `json:"chains"`
}

type SystemContractsView struct {
	SafeOwner       string                `json:"safe_owner,omitempty"`
	ExecutorAddress string                `json:"executor_address,omitempty"`
	Chains          []ChainContractStatus `json:"chains"`
}

type SettingsView struct {
	MaintenanceFreeze      bool   `json:"maintenance_freeze"`
	AutoSweepEnabled       bool   `json:"auto_sweep_enabled"`
	SweepThresholdMicroUSD int64  `json:"sweep_threshold_micro_usd"`
	SweepThresholdUSD      string `json:"sweep_threshold_usd"`
}

type AuditLogView struct {
	ID         string `json:"id"`
	Actor      string `json:"actor"`
	Action     string `json:"action"`
	EntityType string `json:"entity_type"`
	EntityID   string `json:"entity_id"`
	DetailJSON string `json:"detail_json"`
	ClientIP   string `json:"client_ip"`
	CreatedAt  string `json:"created_at"`
}

type TransferPageView struct {
	Data       []TransferView `json:"data"`
	NextCursor string         `json:"next_cursor,omitempty"`
	HasMore    bool           `json:"has_more"`
}

type AdminOrderPageView struct {
	Data       []AdminOrderView `json:"data"`
	NextCursor string           `json:"next_cursor,omitempty"`
	HasMore    bool             `json:"has_more"`
}

type AdminDepositAccountPageView struct {
	Data       []AdminDepositAccountView `json:"data"`
	NextCursor string                    `json:"next_cursor,omitempty"`
	HasMore    bool                      `json:"has_more"`
}

type WebhookDeliveryPageView struct {
	Data       []WebhookDeliveryView `json:"data"`
	NextCursor string                `json:"next_cursor,omitempty"`
	HasMore    bool                  `json:"has_more"`
}

type AuditLogPageView struct {
	Data       []AuditLogView `json:"data"`
	NextCursor string         `json:"next_cursor,omitempty"`
	HasMore    bool           `json:"has_more"`
}

type SearchResultView struct {
	Transfers       []TransferView            `json:"transfers"`
	Orders          []AdminOrderView          `json:"orders"`
	DepositAccounts []AdminDepositAccountView `json:"deposit_accounts"`
}

type CheckTxResult struct {
	MatchedTransfers []TransferView        `json:"matched_transfers"`
	PendingTransfers []PendingTransferView `json:"pending_transfers"`
}

type VerifyOutboundTxResult struct {
	Verified      bool              `json:"verified"`
	Chain         string            `json:"chain"`
	TxHash        string            `json:"tx_hash"`
	Confirmations int64             `json:"confirmations"`
	MinRequired   int64             `json:"min_confirmations"`
	Transfers     []OnChainTransfer `json:"transfers"`
}

// --- Standard Webhooks 1.0/5.0 Strongly-Typed Event Envelopes ---

// WebhookEnvelope is the uniform top-level JSON structure emitted for every PayHex webhook event.
type WebhookEnvelope[T any] struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Data      T      `json:"data"`
}

type DepositTransferEventData struct {
	TransferID       string            `json:"transfer_id"`
	DepositAccountID string            `json:"deposit_account_id"`
	ExternalUserID   string            `json:"external_user_id"`
	Metadata         map[string]string `json:"metadata"`
	Chain            string            `json:"chain"`
	TokenSymbol      string            `json:"token_symbol"`
	TokenContract    string            `json:"token_contract"`
	TxHash           string            `json:"tx_hash"`
	LogIndex         int64             `json:"log_index"`
	FromAddress      string            `json:"from_address"`
	ToAddress        string            `json:"to_address"`
	RawAmount        string            `json:"raw_amount"`
	AmountMicroUSD   int64             `json:"amount_micro_usd"`
	AmountUSD        string            `json:"amount_usd"`
	KytStatus        string            `json:"kyt_status,omitempty"`
	ManuallyApproved bool              `json:"manually_approved,omitempty"`
}

type ManualReviewEventData struct {
	TransferID      string            `json:"transfer_id"`
	OwnerKind       string            `json:"owner_kind"`
	OwnerID         string            `json:"owner_id"`
	ExternalUserID  string            `json:"external_user_id,omitempty"`
	ExternalOrderID string            `json:"external_order_id,omitempty"`
	Metadata        map[string]string `json:"metadata"`
	Chain           string            `json:"chain"`
	TokenSymbol     string            `json:"token_symbol"`
	TokenContract   string            `json:"token_contract"`
	TxHash          string            `json:"tx_hash"`
	LogIndex        int64             `json:"log_index"`
	FromAddress     string            `json:"from_address"`
	ToAddress       string            `json:"to_address"`
	RawAmount       string            `json:"raw_amount"`
	AmountMicroUSD  int64             `json:"amount_micro_usd"`
	AmountUSD       string            `json:"amount_usd"`
	Reason          string            `json:"reason"`
	KytStatus       string            `json:"kyt_status"`
}

type AddressQuarantinedEventData struct {
	OwnerKind          string `json:"owner_kind"`
	OwnerID            string `json:"owner_id"`
	ExternalUserID     string `json:"external_user_id,omitempty"`
	QuarantinedAddress string `json:"quarantined_address"`
	NewActiveAddress   string `json:"new_active_address,omitempty"`
	Reason             string `json:"reason"`
	TransferID         string `json:"transfer_id"`
}

type OrderEventData struct {
	OrderID           string            `json:"order_id"`
	ExternalOrderID   string            `json:"external_order_id"`
	Status            string            `json:"status"`
	Metadata          map[string]string `json:"metadata"`
	AmountMicroUSD    int64             `json:"amount_micro_usd"`
	AmountUSD         string            `json:"amount_usd"`
	PaidMicroUSD      int64             `json:"paid_micro_usd"`
	PaidUSD           string            `json:"paid_usd"`
	RemainingMicroUSD int64             `json:"remaining_micro_usd"`
	RemainingUSD      string            `json:"remaining_usd"`
	TransferID        string            `json:"transfer_id,omitempty"`
	TxHash            string            `json:"tx_hash,omitempty"`
	Chain             string            `json:"chain,omitempty"`
	TokenSymbol       string            `json:"token_symbol,omitempty"`
	ManuallyApproved  bool              `json:"manually_approved,omitempty"`
	ManuallyCompleted bool              `json:"manually_completed,omitempty"`
}

type WebhookTestEventData struct {
	AppID   string `json:"app_id"`
	Message string `json:"message"`
}
