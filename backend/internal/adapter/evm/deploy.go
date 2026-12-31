package evm

import (
	"context"
	"encoding/hex"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/payhex/payhex/backend/internal/gateway"
	"github.com/payhex/payhex/backend/internal/kit"
)

// DeterministicDeploymentPlan holds cross-chain CREATE2 addresses and initcodes
// computed purely offline from the locked PayHex.sol creation bytecode (zero Foundry required).
type DeterministicDeploymentPlan struct {
	CompilerSpec           string
	SafeOwner              string
	InitialVault           string
	VaultRegistry          string
	ReceiverDeployer       string
	ReceiverImplementation string
	VaultRegistryInitCode  []byte
	DeployerInitCode       []byte
}

func encodeConstructorArgs(typesList []string, values ...any) ([]byte, error) {
	args := make(abi.Arguments, 0, len(typesList))
	for _, ts := range typesList {
		t, err := abi.NewType(ts, "", nil)
		if err != nil {
			return nil, err
		}
		args = append(args, abi.Argument{Type: t})
	}
	return args.Pack(values...)
}

// PlanDeterministicDeployment computes the exact cross-chain CREATE2 deployment addresses offline.
func PlanDeterministicDeployment(safeOwnerHex, initialVaultHex string) (DeterministicDeploymentPlan, error) {
	ownerAddr, err := parseAddressStrict(safeOwnerHex)
	if err != nil {
		return DeterministicDeploymentPlan{}, fmt.Errorf("safeOwner: %w", err)
	}
	vaultAddr, err := parseAddressStrict(initialVaultHex)
	if err != nil {
		return DeterministicDeploymentPlan{}, fmt.Errorf("initialVault: %w", err)
	}
	vrCode, err := hex.DecodeString(VaultRegistryCreationBytecodeHex)
	if err != nil {
		return DeterministicDeploymentPlan{}, fmt.Errorf("decode VaultRegistry bytecode: %w", err)
	}
	rdCode, err := hex.DecodeString(ReceiverDeployerCreationBytecodeHex)
	if err != nil {
		return DeterministicDeploymentPlan{}, fmt.Errorf("decode ReceiverDeployer bytecode: %w", err)
	}

	vrArgs, err := encodeConstructorArgs([]string{"address", "address"}, ownerAddr, vaultAddr)
	if err != nil {
		return DeterministicDeploymentPlan{}, err
	}
	vrInit := append(append([]byte{}, vrCode...), vrArgs...)

	factoryAddr := common.HexToAddress(NickCreate2FactoryHex)
	var zeroSalt [32]byte
	vrAddr := crypto.CreateAddress2(factoryAddr, zeroSalt, crypto.Keccak256(vrInit))

	rdArgs, err := encodeConstructorArgs([]string{"address"}, vrAddr)
	if err != nil {
		return DeterministicDeploymentPlan{}, err
	}
	rdInit := append(append([]byte{}, rdCode...), rdArgs...)
	rdAddr := crypto.CreateAddress2(factoryAddr, zeroSalt, crypto.Keccak256(rdInit))

	// ReceiverDeployer constructor runs `implementation = address(new Receiver(registry_))` at nonce 1.
	implAddr := crypto.CreateAddress(rdAddr, 1)

	return DeterministicDeploymentPlan{
		CompilerSpec:           ContractCompilerSpec,
		SafeOwner:              ownerAddr.Hex(),
		InitialVault:           vaultAddr.Hex(),
		VaultRegistry:          vrAddr.Hex(),
		ReceiverDeployer:       rdAddr.Hex(),
		ReceiverImplementation: implAddr.Hex(),
		VaultRegistryInitCode:  vrInit,
		DeployerInitCode:       rdInit,
	}, nil
}

// BuildSafeGovernanceBatch builds a drag-and-drop Safe Transaction Builder JSON to whitelist
// all official native stablecoins (and optionally authorize an auto-sweep executor) in VaultRegistry.
func BuildSafeGovernanceBatch(spec gateway.EVMChainSpec, vaultRegistryHex, executorHex string) (map[string]any, error) {
	regChecksum := kit.EIP55Checksum(vaultRegistryHex)
	txs := make([]map[string]any, 0, len(spec.Tokens)+1)
	for _, tk := range spec.Tokens {
		data, err := contractABI.Pack("setToken", common.HexToAddress(tk.Contract), true)
		if err != nil {
			return nil, err
		}
		txs = append(txs, map[string]any{
			"to":    regChecksum,
			"value": "0",
			"data":  hexutil.Encode(data),
		})
	}
	if strings.TrimSpace(executorHex) != "" {
		if exAddr, err := parseAddressStrict(executorHex); err == nil {
			if data, err := contractABI.Pack("setExecutor", exAddr, true); err == nil {
				txs = append(txs, map[string]any{
					"to":    regChecksum,
					"value": "0",
					"data":  hexutil.Encode(data),
				})
			}
		}
	}
	return safeBatch(spec.ChainID, fmt.Sprintf("PayHex Governance Setup (%s)", spec.DisplayName), fmt.Sprintf("Whitelist native stablecoins & executor in VaultRegistry %s", regChecksum), txs), nil
}

func (c *Client) SafeSweepBatch(chainID uint64, call gateway.BatchSweepCall, name, description string) map[string]any {
	return safeBatch(chainID, name, description, []map[string]any{{"to": kit.EIP55Checksum(call.ToAddress), "value": "0", "data": call.Calldata}})
}

func safeBatch(chainID uint64, name, description string, txs []map[string]any) map[string]any {
	return map[string]any{
		"version":   "1.0",
		"chainId":   strconv.FormatUint(chainID, 10),
		"createdAt": time.Now().UTC().UnixMilli(),
		"meta": map[string]any{
			"name":                    name,
			"description":             description,
			"txBuilderVersion":        "1.16.3",
			"createdFromSafeAddress":  "",
			"createdFromOwnerAddress": "",
		},
		"transactions": txs,
	}
}

// ChainDeployReport summarizes a live pure-Go zero-Foundry CLI deployment on a single EVM chain.
type ChainDeployReport struct {
	ChainCode              string
	ChainID                uint64
	VaultRegistry          string
	ReceiverDeployer       string
	ReceiverImplementation string
	RegistryTxHash         string
	DeployerTxHash         string
	TokensWhitelisted      []string
	ExecutorAuthorized     bool
	NeedsSafeGovernance    bool
}

func (c *Client) sendAndWaitTx(ctx context.Context, chainID uint64, rpcURL, privKeyHex string, to common.Address, data []byte) (string, error) {
	pk, fromAddr, err := parsePrivKeyECDSA(privKeyHex)
	if err != nil {
		return "", err
	}
	ec, raw, err := c.dial(ctx, rpcURL)
	if err != nil {
		return "", err
	}
	defer raw.Close()

	nonce, err := ec.PendingNonceAt(ctx, fromAddr)
	if err != nil {
		return "", err
	}
	estGas, err := ec.EstimateGas(ctx, ethereum.CallMsg{From: fromAddr, To: &to, Data: data})
	if err != nil {
		return "", fmt.Errorf("estimate gas: %s", kit.RedactSensitive(err.Error()))
	}
	gasLimit := estGas + estGas/4 + 50_000
	priorityFee, maxFee, err := suggestEIP1559Fees(ctx, ec)
	if err != nil {
		return "", err
	}

	cid := new(big.Int).SetUint64(chainID)
	tx := types.NewTx(&types.DynamicFeeTx{
		ChainID:   cid,
		Nonce:     nonce,
		GasTipCap: priorityFee,
		GasFeeCap: maxFee,
		Gas:       gasLimit,
		To:        &to,
		Value:     big.NewInt(0),
		Data:      data,
	})
	signedTx, err := types.SignTx(tx, types.LatestSignerForChainID(cid), pk)
	if err != nil {
		return "", err
	}
	if err := ec.SendTransaction(ctx, signedTx); err != nil {
		return "", fmt.Errorf("sendTransaction: %s", kit.RedactSensitive(err.Error()))
	}
	txHash := strings.ToLower(signedTx.Hash().Hex())

	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		rec, err := ec.TransactionReceipt(ctx, signedTx.Hash())
		if err == nil && rec.TxHash == signedTx.Hash() {
			if rec.Status != types.ReceiptStatusSuccessful {
				return txHash, fmt.Errorf("transaction %s reverted on chain", txHash)
			}
			return txHash, nil
		}
		select {
		case <-ctx.Done():
			return txHash, ctx.Err()
		case <-time.After(1200 * time.Millisecond):
		}
	}
	return txHash, fmt.Errorf("timed out waiting for transaction %s confirmation", txHash)
}

// DeployContractsOnChain deploys VaultRegistry + ReceiverDeployer via Nick's CREATE2 factory using pure Go.
// If deployerPrivKey's address equals safeOwner, it also whitelists tokens (and optional executor) automatically.
func (c *Client) DeployContractsOnChain(
	ctx context.Context,
	spec gateway.EVMChainSpec,
	rpcURL, deployerPrivKeyHex, safeOwnerHex, initialVaultHex, executorHex string,
) (ChainDeployReport, error) {
	plan, err := PlanDeterministicDeployment(safeOwnerHex, initialVaultHex)
	if err != nil {
		return ChainDeployReport{}, err
	}
	ec, raw, err := c.dial(ctx, rpcURL)
	if err != nil {
		return ChainDeployReport{}, err
	}
	defer raw.Close()

	factoryAddr := common.HexToAddress(NickCreate2FactoryHex)
	fCode, err := ec.CodeAt(ctx, factoryAddr, nil)
	if err != nil || len(fCode) == 0 {
		return ChainDeployReport{}, fmt.Errorf("Nick CREATE2 factory %s not deployed on %s", NickCreate2FactoryHex, spec.Code)
	}
	cid, err := ec.ChainID(ctx)
	if err != nil || cid.Uint64() != spec.ChainID {
		return ChainDeployReport{}, fmt.Errorf("RPC chainId mismatch for %s: got %v, expected %d", spec.Code, cid, spec.ChainID)
	}

	rep := ChainDeployReport{
		ChainCode:              spec.Code,
		ChainID:                spec.ChainID,
		VaultRegistry:          plan.VaultRegistry,
		ReceiverDeployer:       plan.ReceiverDeployer,
		ReceiverImplementation: plan.ReceiverImplementation,
	}

	zeroSalt := make([]byte, 32)
	vrAddr := common.HexToAddress(plan.VaultRegistry)
	if code, err := ec.CodeAt(ctx, vrAddr, nil); err != nil {
		return rep, err
	} else if len(code) == 0 {
		calldata := append(append([]byte{}, zeroSalt...), plan.VaultRegistryInitCode...)
		txHash, err := c.sendAndWaitTx(ctx, spec.ChainID, rpcURL, deployerPrivKeyHex, factoryAddr, calldata)
		if err != nil {
			return rep, fmt.Errorf("deploy VaultRegistry: %w", err)
		}
		rep.RegistryTxHash = txHash
	}

	rdAddr := common.HexToAddress(plan.ReceiverDeployer)
	if code, err := ec.CodeAt(ctx, rdAddr, nil); err != nil {
		return rep, err
	} else if len(code) == 0 {
		calldata := append(append([]byte{}, zeroSalt...), plan.DeployerInitCode...)
		txHash, err := c.sendAndWaitTx(ctx, spec.ChainID, rpcURL, deployerPrivKeyHex, factoryAddr, calldata)
		if err != nil {
			return rep, fmt.Errorf("deploy ReceiverDeployer: %w", err)
		}
		rep.DeployerTxHash = txHash
	}

	chk := c.InspectChainContract(ctx, spec, rpcURL, plan.VaultRegistry, plan.ReceiverDeployer, plan.ReceiverImplementation, plan.SafeOwner, "")
	if chk.Error != "" || !chk.OwnerMatches || !chk.ImplementationMatches {
		return rep, fmt.Errorf("post-deploy verification failed: %+v", chk)
	}

	_, deployerAddr, err := parsePrivKeyECDSA(deployerPrivKeyHex)
	if err != nil {
		return rep, err
	}
	if strings.EqualFold(deployerAddr.Hex(), plan.SafeOwner) {
		for _, tk := range spec.Tokens {
			tokAddr := common.HexToAddress(tk.Contract)
			if tokCode, _ := ec.CodeAt(ctx, tokAddr, nil); len(tokCode) == 0 {
				continue
			}
			if vals, aErr := callContract(ctx, ec, vrAddr, "allowedTokens", tokAddr); aErr == nil && len(vals) > 0 && vals[0].(bool) {
				rep.TokensWhitelisted = append(rep.TokensWhitelisted, tk.Symbol)
				continue
			}
			cd, err := contractABI.Pack("setToken", tokAddr, true)
			if err != nil {
				return rep, err
			}
			if _, err := c.sendAndWaitTx(ctx, spec.ChainID, rpcURL, deployerPrivKeyHex, vrAddr, cd); err != nil {
				return rep, fmt.Errorf("whitelist %s: %w", tk.Symbol, err)
			}
			rep.TokensWhitelisted = append(rep.TokensWhitelisted, tk.Symbol)
		}
		if strings.TrimSpace(executorHex) != "" {
			if exAddr, exErr := parseAddressStrict(executorHex); exErr == nil {
				if vals, cErr := callContract(ctx, ec, vrAddr, "canSweep", exAddr); cErr == nil && len(vals) > 0 && vals[0].(bool) {
					rep.ExecutorAuthorized = true
				} else if cd, err := contractABI.Pack("setExecutor", exAddr, true); err == nil {
					if _, err := c.sendAndWaitTx(ctx, spec.ChainID, rpcURL, deployerPrivKeyHex, vrAddr, cd); err != nil {
						return rep, fmt.Errorf("authorize executor: %w", err)
					}
					rep.ExecutorAuthorized = true
				}
			}
		}
	} else {
		rep.NeedsSafeGovernance = true
	}
	return rep, nil
}

func (c *Client) ValidateManifest() error {
	base, ok := c.cfg.CanonicalDeployment()
	if !ok || !strings.EqualFold(c.cfg.Manifest.SafeOwner, c.cfg.SafeOwner) {
		return fmt.Errorf("missing manifest or inconsistent Safe owner")
	}
	plan, err := PlanDeterministicDeployment(c.cfg.SafeOwner, base.DefaultVault)
	if err != nil {
		return err
	}
	for code, dep := range c.cfg.Manifest.Chains {
		spec, ok := c.ChainSpec(code)
		if !ok || dep.ChainID != spec.ChainID || !strings.EqualFold(dep.VaultRegistry, plan.VaultRegistry) || !strings.EqualFold(dep.ReceiverDeployer, plan.ReceiverDeployer) || !strings.EqualFold(dep.ReceiverImplementation, plan.ReceiverImplementation) || !strings.EqualFold(dep.DefaultVault, base.DefaultVault) {
			return fmt.Errorf("chain %s does not match the embedded contract build and deployment parameters", code)
		}
	}
	return nil
}
