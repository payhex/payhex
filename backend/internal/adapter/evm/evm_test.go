package evm

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/payhex/payhex/backend/internal/gateway"
	"github.com/payhex/payhex/backend/internal/kit"
)

func TestArtifactChecksumsAndDeterministicDeploymentPlan(t *testing.T) {
	vrBytes, err := hex.DecodeString(VaultRegistryCreationBytecodeHex)
	if err != nil || len(vrBytes) == 0 {
		t.Fatalf("decode VaultRegistry bytecode: %v", err)
	}
	vrSum := sha256.Sum256(vrBytes)
	if hex.EncodeToString(vrSum[:]) != VaultRegistryCreationBytecodeSHA256 {
		t.Fatalf("VaultRegistry SHA256 mismatch")
	}

	rdBytes, err := hex.DecodeString(ReceiverDeployerCreationBytecodeHex)
	if err != nil || len(rdBytes) == 0 {
		t.Fatalf("decode ReceiverDeployer bytecode: %v", err)
	}
	rdSum := sha256.Sum256(rdBytes)
	if hex.EncodeToString(rdSum[:]) != ReceiverDeployerCreationBytecodeSHA256 {
		t.Fatalf("ReceiverDeployer SHA256 mismatch")
	}

	plan, err := PlanDeterministicDeployment("0x5afe000000000000000000000000000000000001", "0x5afe000000000000000000000000000000000001")
	if err != nil {
		t.Fatal(err)
	}
	if plan.VaultRegistry != "0xe968bB5B476AEF327ADC8356dBAAE27b9C344F21" ||
		plan.ReceiverDeployer != "0xc049716B07c4B07fe2985583C06118CFc40E0410" ||
		plan.ReceiverImplementation != "0x6801c7350589e551E740E2d75b3582FA89cD9B1b" {
		t.Fatalf("deployment addresses changed: %+v", plan)
	}
	if sig := contractABI.Methods["batchSweep"].Sig; sig != "batchSweep(bytes32,address,address,bytes32[],uint256[])" {
		t.Fatalf("unexpected sweep ABI: %s", sig)
	}

	// Deterministic CREATE2 receiver prediction differs across distinct appHashes
	appA := kit.AppHashHex("app_alpha")
	appB := kit.AppHashHex("app_beta")
	salt := "0x1111111111111111111111111111111111111111111111111111111111111111"
	addrA, err := PredictCreate2Receiver(plan.ReceiverDeployer, plan.ReceiverImplementation, appA, salt)
	if err != nil {
		t.Fatal(err)
	}
	addrB, err := PredictCreate2Receiver(plan.ReceiverDeployer, plan.ReceiverImplementation, appB, salt)
	if err != nil {
		t.Fatal(err)
	}
	if strings.EqualFold(addrA, addrB) {
		t.Fatalf("expected distinct addresses for different apps")
	}

	call, err := EncodeBatchSweepCall(plan.ReceiverDeployer, appA, BSCUSDTContractHex, plan.InitialVault, []string{salt}, []string{"5000000"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(call.Calldata, "0x") || len(call.Calldata) < 200 {
		t.Fatalf("unexpected batchSweep calldata: %s", call.Calldata)
	}

	c := NewClient(kit.Config{DevMode: true})
	bscSpec, ok := c.ChainSpec("bsc")
	if !ok {
		t.Fatal("missing bsc spec")
	}
	safeBatch, err := BuildSafeGovernanceBatch(bscSpec, plan.VaultRegistry, "0x000000000000000000000000000000000000e001")
	if err != nil {
		t.Fatal(err)
	}
	txs, _ := safeBatch["transactions"].([]map[string]any)
	if len(txs) != len(bscSpec.Tokens)+1 {
		t.Fatalf("expected %d Safe governance txs (tokens + executor), got %d", len(bscSpec.Tokens)+1, len(txs))
	}
}

func TestReadPairFailover(t *testing.T) {
	read := func(source string) (string, error) {
		switch source {
		case "timeout":
			return "", errors.New("timeout")
		case "reorg":
			return "", gateway.ErrRPCDisagreement
		}
		return source, nil
	}
	if value, err := readPair([]string{"A", "timeout", "a"}, read, strings.EqualFold); err != nil || value != "A" {
		t.Fatalf("unavailable endpoint prevented failover: %q %v", value, err)
	}
	if _, err := readPair([]string{"timeout", "A"}, read, strings.EqualFold); err == nil {
		t.Fatal("one response is insufficient")
	}
	for _, second := range []string{"B", "reorg"} {
		if _, err := readPair([]string{"A", second, "a"}, read, strings.EqualFold); !errors.Is(err, gateway.ErrRPCDisagreement) {
			t.Fatalf("third provider masked %q: %v", second, err)
		}
	}
}
