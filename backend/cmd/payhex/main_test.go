package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/payhex/payhex/backend/internal/kit"
)

func TestDemoIsolatedFromLiveConfig(t *testing.T) {
	t.Setenv("PAYHEX_DATA_DIR", t.TempDir())
	t.Setenv("PAYHEX_EXECUTOR_KEY_FILE", "live.key")
	t.Setenv("PAYHEX_RPC_BSC", "https://a.example,https://b.example")
	t.Setenv("PAYHEX_ALERT_WEBHOOK_URL", "https://alerts.example")
	t.Setenv("PAYHEX_DEV_MODE", "true")
	t.Setenv("PAYHEX_DEPLOYMENTS_FILE", "")
	t.Setenv("PAYHEX_ENCRYPTION_KEY", "")
	live, err := serverConfig(false)
	if err != nil || live.DevMode {
		t.Fatalf("serve entered simulation: %v", err)
	}
	demo, err := serverConfig(true)
	if err != nil || !demo.DevMode || demo.DataDir != "" || demo.ExecutorKeyFile != "" || demo.RPCBSC != "" || demo.AlertWebhookURL != "" || len(demo.MasterKeyBytes) != 32 {
		t.Fatalf("simulation inherited live data or credentials: %v", err)
	}
}

func TestInitChainExtendsOnlyMatchingDestination(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "plan.json")
	t.Setenv("PAYHEX_DEPLOYMENTS_FILE", filepath.Join(dir, "unrelated.json"))
	t.Setenv("PAYHEX_ENCRYPTION_KEY", "")
	const owner = "0x5afe000000000000000000000000000000000001"
	plan := func(chain, vault string) error {
		return cmdInitChain([]string{"--owner", owner, "--vault", vault, "--out", path, "--chains", chain})
	}
	for _, chain := range []string{"bsc", "base"} {
		if err := plan(chain, owner); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var manifest kit.DeploymentManifest
	if err := json.Unmarshal(data, &manifest); err != nil || len(manifest.Chains) != 2 {
		t.Fatalf("incomplete destination: %v", err)
	}
	if err := plan("polygon", "0x5afe000000000000000000000000000000000002"); err == nil {
		t.Fatal("existing manifest overwritten with a different plan")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(data) {
		t.Fatal("destination changed after mismatch")
	}
}
