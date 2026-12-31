package kit

import (
	"encoding/base32"
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"strings"

	"github.com/caarlos0/env/v11"
	"golang.org/x/net/publicsuffix"
)

// Config holds immutable infrastructure root trust & credentials injected strictly via environment.
// None of these fields are ever stored in SQLite or backed up to object storage.
type Config struct {
	PublicOrigin string `env:"PAYHEX_PUBLIC_URL" envDefault:"http://127.0.0.1:8080"`
	PublicAddr   string `env:"PAYHEX_PUBLIC_ADDR" envDefault:"0.0.0.0:8080"`
	AdminAddr    string `env:"PAYHEX_ADMIN_ADDR" envDefault:"127.0.0.1:8090"`
	DataDir      string `env:"PAYHEX_DATA_DIR" envDefault:"./data"`
	Litestream   bool   `env:"PAYHEX_LITESTREAM" envDefault:"false"`
	DevMode      bool   `env:"-"`

	DataEncryptionKey string `env:"PAYHEX_ENCRYPTION_KEY"`

	// Trusted reverse proxy header policy (enable ONLY when sitting behind Cloudflare)
	TrustCFHeaders bool `env:"PAYHEX_TRUST_CF_HEADERS" envDefault:"false"`

	// Admin auth mode: "cf_access" or "local_totp"
	AdminAuthMode      string `env:"PAYHEX_ADMIN_AUTH_MODE" envDefault:"local_totp"`
	CFAccessTeamDomain string `env:"PAYHEX_CF_ACCESS_TEAM_DOMAIN"`
	CFAccessAUD        string `env:"PAYHEX_CF_ACCESS_AUD"`
	AdminEmails        string `env:"PAYHEX_ADMIN_EMAILS"`
	AdminEmail         string `env:"PAYHEX_ADMIN_EMAIL" envDefault:"admin@payhex.local"`
	AdminPasswordHash  string `env:"PAYHEX_ADMIN_PASSWORD_HASH"`
	AdminTOTPSecret    string `env:"PAYHEX_ADMIN_TOTP_SECRET"`

	// Immutable CREATE2 deployment trust anchor
	SafeOwner       string `env:"PAYHEX_SAFE_OWNER"`
	DeploymentsFile string `env:"PAYHEX_DEPLOYMENTS_FILE" envDefault:"./deployments.json"`
	ExecutorKeyFile string `env:"PAYHEX_EXECUTOR_KEY_FILE"`

	// Independent RPC lists per chain (comma-separated, at least two independent providers required)
	RPCBSC      string `env:"PAYHEX_RPC_BSC"`
	RPCArbitrum string `env:"PAYHEX_RPC_ARBITRUM"`
	RPCBase     string `env:"PAYHEX_RPC_BASE"`
	RPCPolygon  string `env:"PAYHEX_RPC_POLYGON"`

	GoPlusAppKey    string `env:"PAYHEX_GOPLUS_APP_KEY"`
	GoPlusAppSecret string `env:"PAYHEX_GOPLUS_APP_SECRET"`

	// Native lightweight alerting (zero logging sidecar required)
	AlertWebhookURL      string `env:"PAYHEX_ALERT_WEBHOOK_URL"`
	TelegramBotToken     string `env:"PAYHEX_TELEGRAM_BOT_TOKEN"`
	TelegramUrgentChatID string `env:"PAYHEX_TELEGRAM_URGENT_CHAT_ID"`
	TelegramNormalChatID string `env:"PAYHEX_TELEGRAM_NORMAL_CHAT_ID"`

	// Parsed runtime caches (populated at startup)
	MasterKeyBytes  []byte              `env:"-"`
	Manifest        *DeploymentManifest `env:"-"`
	ExecutorAddress string              `env:"-"`
}

// DeploymentManifest is the public, non-secret CREATE2 deployment manifest exported by `payhex init-chain`.
type DeploymentManifest struct {
	SafeOwner string                     `json:"safe_owner"`
	Chains    map[string]ChainDeployment `json:"chains"`
}

type ChainDeployment struct {
	ChainID                uint64 `json:"chain_id"`
	VaultRegistry          string `json:"vault_registry"`
	ReceiverDeployer       string `json:"receiver_deployer"`
	ReceiverImplementation string `json:"receiver_implementation"`
	DefaultVault           string `json:"default_vault"`
}

func LoadConfig() (Config, error) {
	return LoadConfigWithManifest("")
}

// LoadConfigWithManifest lets init-chain validate and extend only its destination.
func LoadConfigWithManifest(path string) (Config, error) {
	cfg, err := env.ParseAs[Config]()
	if err != nil {
		return Config{}, fmt.Errorf("parse env config: %w", err)
	}
	cfg.PublicOrigin = strings.TrimRight(strings.TrimSpace(cfg.PublicOrigin), "/")
	if strings.TrimSpace(cfg.DataEncryptionKey) != "" {
		key, err := ParseMasterKey(cfg.DataEncryptionKey)
		if err != nil {
			return Config{}, fmt.Errorf("PAYHEX_ENCRYPTION_KEY: %w", err)
		}
		cfg.MasterKeyBytes = key
	}
	if path != "" {
		cfg.DeploymentsFile = path
	}
	if strings.TrimSpace(cfg.DeploymentsFile) != "" {
		if raw, err := os.ReadFile(cfg.DeploymentsFile); err == nil {
			var m DeploymentManifest
			if err := json.Unmarshal(raw, &m); err != nil {
				return Config{}, fmt.Errorf("parse deployment manifest %s: %w", cfg.DeploymentsFile, err)
			}
			cfg.Manifest = &m
		} else if !os.IsNotExist(err) {
			return Config{}, fmt.Errorf("read deployment manifest %s: %w", cfg.DeploymentsFile, err)
		}
	}
	return cfg, nil
}

// RPCURLsForChain parses comma-separated RPC endpoints for a chain code.
func (c Config) RPCURLsForChain(code string) []string {
	var raw string
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "bsc":
		raw = c.RPCBSC
	case "arbitrum":
		raw = c.RPCArbitrum
	case "base":
		raw = c.RPCBase
	case "polygon":
		raw = c.RPCPolygon
	}
	var out []string
	seen := make(map[string]bool)
	for _, part := range strings.Split(raw, ",") {
		u, err := url.Parse(strings.TrimSpace(part))
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.Fragment != "" {
			continue
		}
		host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
		if ip, err := netip.ParseAddr(host); err == nil {
			host = ip.Unmap().String()
		} else if domain, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
			host = domain
		}
		if !seen[host] {
			seen[host] = true
			out = append(out, u.String())
		}
	}
	return out
}

// AllowedAdminEmailList returns normalized lowercase emails allowed in cf_access mode.
func (c Config) AllowedAdminEmailList() []string {
	var out []string
	for _, p := range strings.Split(c.AdminEmails, ",") {
		if e := strings.ToLower(strings.TrimSpace(p)); e != "" {
			out = append(out, e)
		}
	}
	return out
}

// DeploymentForChain returns the immutable CREATE2 deployment descriptor for a chain if loaded.
func (c Config) DeploymentForChain(code string) (ChainDeployment, bool) {
	if c.Manifest == nil || len(c.Manifest.Chains) == 0 {
		return ChainDeployment{}, false
	}
	d, ok := c.Manifest.Chains[strings.ToLower(strings.TrimSpace(code))]
	return d, ok
}

// IsChainPayable reports whether a chain has both RPC connectivity and contract deployment configured.
func (c Config) IsChainPayable(code string) bool {
	if c.DevMode {
		return true
	}
	if len(c.RPCURLsForChain(code)) < 2 {
		return false
	}
	dep, ok := c.DeploymentForChain(code)
	if !ok || dep.ChainID == 0 {
		return false
	}
	for _, v := range []string{dep.ReceiverDeployer, dep.ReceiverImplementation, dep.VaultRegistry, dep.DefaultVault} {
		if _, valid := NormalizeAddress(v); !valid {
			return false
		}
	}
	return true
}

// TOTPRequired reports whether local admin login requires a valid RFC 6238 2FA code.
func (c Config) TOTPRequired() bool {
	if strings.ToLower(strings.TrimSpace(c.AdminAuthMode)) != "local_totp" {
		return false
	}
	return !c.DevMode || strings.TrimSpace(c.AdminTOTPSecret) != ""
}

// ValidateAdminAuth fails fast if production admin authentication is missing mandatory credentials or 2FA.
func (c Config) ValidateAdminAuth() error {
	mode := strings.ToLower(strings.TrimSpace(c.AdminAuthMode))
	switch mode {
	case "cf_access":
		if !c.DevMode && (strings.TrimSpace(c.CFAccessTeamDomain) == "" || strings.TrimSpace(c.CFAccessAUD) == "") {
			return fmt.Errorf("PAYHEX_ADMIN_AUTH_MODE=cf_access requires PAYHEX_CF_ACCESS_TEAM_DOMAIN and PAYHEX_CF_ACCESS_AUD")
		}
		return nil
	case "local_totp":
		sec := strings.TrimSpace(c.AdminTOTPSecret)
		if !c.DevMode {
			if !strings.HasPrefix(strings.TrimSpace(c.AdminPasswordHash), "$argon2id$") {
				return fmt.Errorf("production local_totp mode requires a valid Argon2id PAYHEX_ADMIN_PASSWORD_HASH (run `payhex init-admin`)")
			}
			if sec == "" {
				return fmt.Errorf("production local_totp mode REQUIRES mandatory 2FA: set PAYHEX_ADMIN_TOTP_SECRET (run `payhex init-admin`) or switch to PAYHEX_ADMIN_AUTH_MODE=cf_access")
			}
		}
		if sec != "" {
			clean := strings.TrimRight(strings.ToUpper(strings.ReplaceAll(sec, " ", "")), "=")
			raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(clean)
			if err != nil || len(raw) < 10 {
				return fmt.Errorf("PAYHEX_ADMIN_TOTP_SECRET must be a valid Base32 secret (>= 80-bit entropy)")
			}
		}
		return nil
	default:
		return fmt.Errorf("unsupported PAYHEX_ADMIN_AUTH_MODE %q (expected \"cf_access\" or \"local_totp\")", c.AdminAuthMode)
	}
}

// CanonicalDeployment returns any configured chain deployment (all chains share identical CREATE2 addresses).
func (c Config) CanonicalDeployment() (ChainDeployment, bool) {
	if c.Manifest == nil || len(c.Manifest.Chains) == 0 {
		return ChainDeployment{}, false
	}
	for _, code := range []string{"bsc", "arbitrum", "base", "polygon"} {
		if d, ok := c.Manifest.Chains[code]; ok && d.ReceiverDeployer != "" && d.ReceiverImplementation != "" {
			return d, true
		}
	}
	for _, d := range c.Manifest.Chains {
		if d.ReceiverDeployer != "" && d.ReceiverImplementation != "" {
			return d, true
		}
	}
	return ChainDeployment{}, false
}
