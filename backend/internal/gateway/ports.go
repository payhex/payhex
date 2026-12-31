package gateway

import (
	"context"
	"errors"
)

var (
	ErrRPCDisagreement = errors.New("RPC_DISAGREEMENT")
	ErrRPCUnstable     = errors.New("RPC observations not yet consistent")
)

// Immutable 4-chain EVM baseline.
const (
	ChainBSC      = "bsc"
	ChainArbitrum = "arbitrum"
	ChainBase     = "base"
	ChainPolygon  = "polygon"
)

const (
	TokenUSDT = "USDT"
	TokenUSDC = "USDC"
)

// Receiver/transfer owner kinds (aligned with table names).
const (
	OwnerDepositAccount = "deposit_account"
	OwnerPaymentOrder   = "payment_order"
)

// KYT statuses.
const (
	KYTStatusClean   = "clean"
	KYTStatusFlagged = "flagged"
	KYTStatusError   = "error"
)

// Transfer statuses.
const (
	TransferStatusCredited     = "credited"
	TransferStatusBelowMinimum = "below_minimum"
	TransferStatusManualReview = "manual_review"
	TransferStatusRejected     = "rejected"
	TransferStatusTreasuryOnly = "treasury_only"
)

// Payment order statuses.
const (
	OrderStatusOpen   = "open"
	OrderStatusPaid   = "paid"
	OrderStatusClosed = "closed"
)

// Sweep batch statuses (flat 3-state, zero auto-RBF; >5m pending derives needs_attention).
const (
	SweepStatusPending   = "pending"
	SweepStatusConfirmed = "confirmed"
	SweepStatusVoided    = "voided"
)

// Standard Webhooks event types.
const (
	EventDepositCredited     = "deposit.credited"
	EventDepositBelowMinimum = "deposit.below_minimum"
	EventDepositManualReview = "deposit.manual_review"
	EventAddressQuarantined  = "address.quarantined"
	EventOrderPartial        = "order.partial"
	EventOrderPaid           = "order.paid"
	EventOrderExpired        = "order.expired"
	EventWebhookTest         = "webhook.test"
)

// Non-secret runtime operational settings keys.
const (
	SettingMaintenanceFreeze   = "maintenance_freeze"
	SettingSweepThresholdMicro = "sweep_threshold_micro_usd"
	SettingAutoSweepEnabled    = "auto_sweep_enabled"
)

// EVMTokenSpec is an immutable code-pinned official stablecoin specification.
type EVMTokenSpec struct {
	Symbol           string `json:"symbol"`
	Contract         string `json:"contract"`
	ChecksumContract string `json:"checksum_contract"`
	Decimals         uint8  `json:"decimals"`
}

// EVMChainSpec is an immutable code-pinned EVM protocol specification (never admin-editable).
type EVMChainSpec struct {
	Code                string         `json:"code"`
	ChainID             uint64         `json:"chain_id"`
	DisplayName         string         `json:"display_name"`
	NetworkStandard     string         `json:"network_standard"`
	ExchangeNetworkHint string         `json:"exchange_network_hint"`
	EstimatedArrival    string         `json:"estimated_arrival"`
	Recommended         bool           `json:"recommended"`
	ExplorerBaseURL     string         `json:"explorer_base_url"`
	MinConfirmations    int64          `json:"min_confirmations"`
	NativeSymbol        string         `json:"native_symbol"`
	Tokens              []EVMTokenSpec `json:"tokens"`
}

// OnChainTransfer represents a parsed ERC-20 Transfer log from an EVM chain.
type OnChainTransfer struct {
	Chain          string `json:"chain"`
	TxHash         string `json:"tx_hash"`
	LogIndex       uint64 `json:"log_index"`
	BlockNumber    uint64 `json:"block_number"`
	BlockHash      string `json:"block_hash"`
	Confirmations  int64  `json:"confirmations"`
	TokenSymbol    string `json:"token_symbol"`
	TokenContract  string `json:"token_contract"`
	FromAddress    string `json:"from_address"`
	ToAddress      string `json:"to_address"`
	RawAmount      string `json:"raw_amount"`
	AmountMicroUSD int64  `json:"amount_micro_usd"`
}

// KYTRequest carries parameters for Dual Fail-Closed KYT screening.
type KYTRequest struct {
	ChainID uint64
	Address string
	Chain   string
}

// KYTResult captures the Fail-Closed screening decision and serialized provider detail.
type KYTResult struct {
	Status  string `json:"status"`
	Summary string `json:"summary"`
	Detail  string `json:"detail"`
}

// BatchSweepCall represents an encoded ReceiverDeployer.batchSweep(appHash, token, expectedVault, userSalts[], expectedAmounts[]) call.
type BatchSweepCall struct {
	ToAddress       string   `json:"to_address"`
	Calldata        string   `json:"calldata"`
	AppHash         string   `json:"app_hash"`
	Token           string   `json:"token"`
	ExpectedVault   string   `json:"expected_vault"`
	ExpectedAmounts []string `json:"expected_amounts"`
	UserSalts       []string `json:"user_salts"`
}

// SignedSweepTx holds a locally-signed EIP-1559 sweep transaction with its deterministic txHash.
type SignedSweepTx struct {
	Source   int
	TxHash   string
	RawTxHex string
	Nonce    uint64
}

// SweptLogEvent represents a verified ReceiverDeployer.Swept event parsed from an on-chain receipt.
type SweptLogEvent struct {
	LogIndex uint64
	Deployer string
	AppHash  string
	Receiver string
	Token    string
	Vault    string
	Amount   string
}

// TxReceiptStatus captures confirmation status and verified PayHex Swept logs for a sweep transaction.
type TxReceiptStatus struct {
	To       string
	RawValue string
	Input    string
	LogCount int
	// Evidence includes all receipt logs, including those from unrelated contracts.
	LogsHash      string
	BlockHash     string
	Confirmations int64
	Sender        string
	Nonce         uint64
	Found         bool
	Success       bool
	BlockNumber   uint64
	SweptEvents   []SweptLogEvent
}

// TokenWhitelistStatus reports whether a pinned official stablecoin is whitelisted in VaultRegistry.
type TokenWhitelistStatus struct {
	Symbol   string `json:"symbol"`
	Contract string `json:"contract"`
	Allowed  bool   `json:"allowed"`
}

// ChainContractStatus summarizes read-only on-chain deployment & governance status for one chain.
type ChainContractStatus struct {
	ChainCode             string                 `json:"chain_code"`
	ChainID               uint64                 `json:"chain_id"`
	DisplayName           string                 `json:"display_name"`
	ExplorerBaseURL       string                 `json:"explorer_base_url"`
	RegistryAddress       string                 `json:"registry_address,omitempty"`
	DeployerAddress       string                 `json:"deployer_address,omitempty"`
	ImplementationAddress string                 `json:"implementation_address,omitempty"`
	OnChainOwner          string                 `json:"on_chain_owner,omitempty"`
	OnChainDefaultVault   string                 `json:"on_chain_default_vault,omitempty"`
	Paused                bool                   `json:"paused"`
	OwnerMatches          bool                   `json:"owner_matches"`
	ImplementationMatches bool                   `json:"implementation_matches"`
	ExecutorAuthorized    bool                   `json:"executor_authorized"`
	AllTokensWhitelisted  bool                   `json:"all_tokens_whitelisted"`
	Tokens                []TokenWhitelistStatus `json:"tokens"`
	SafeGovernanceJSON    string                 `json:"safe_governance_json,omitempty"`
	Error                 string                 `json:"error,omitempty"`
}

type ScanResult struct {
	FromBlock uint64
	Transfers []OnChainTransfer
	Block     uint64
	Hash      string
}

// EVMProvider is the narrow port abstracting all EVM JSON-RPC, CREATE2 math, ABI, and tx signing.
type EVMProvider interface {
	SupportedChains() []EVMChainSpec
	ChainSpec(code string) (EVMChainSpec, bool)
	PredictReceiverAddress(deployerHex, implementationHex, appHashHex, saltHex string) (string, error)
	EncodeBatchSweep(deployer, appHash, token, vault string, salts, amounts []string) (BatchSweepCall, error)
	Scan(ctx context.Context, spec EVMChainSpec, cursor uint64, hash string, loadAddresses func() ([]string, error)) (ScanResult, error)
	Transfers(ctx context.Context, spec EVMChainSpec, hash string) ([]OnChainTransfer, error)
	Receipt(ctx context.Context, spec EVMChainSpec, hash string) (TxReceiptStatus, error)
	Vault(ctx context.Context, code, appHash, token string) (string, error)
	Balance(ctx context.Context, code, token, holder string) (string, error)
	GasBalance(ctx context.Context, code, executor string) (string, error)
	GasStatus(code, wei string) (balance, threshold string, low bool)
	SafeSweepBatch(chainID uint64, call BatchSweepCall, name, description string) map[string]any
	SignSweep(ctx context.Context, spec EVMChainSpec, executor string, minNonce uint64, call BatchSweepCall) (SignedSweepTx, error)
	Broadcast(ctx context.Context, code string, signed SignedSweepTx) error
	Inspect(ctx context.Context, spec EVMChainSpec, owner, executor string) ChainContractStatus
}

// KYTProvider is the narrow port for Dual Fail-Closed address risk screening.
type KYTProvider interface {
	CheckKYT(ctx context.Context, req KYTRequest) (KYTResult, error)
}

// WebhookDeliverer sends a single Standard Webhooks signed HTTP POST (with optional grace-period prevSecret).
type WebhookDeliverer interface {
	Deliver(ctx context.Context, targetURL, primarySecret, prevSecret, eventID, payload string) (statusCode int, err error)
}

// Alerter emits severity-tagged operational alerts (p0/p1/p2).
type Alerter interface {
	Notify(ctx context.Context, severity, title, detail string)
}
