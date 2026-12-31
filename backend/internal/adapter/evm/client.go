package evm

import (
	"context"
	"crypto/ecdsa"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/payhex/payhex/backend/internal/adapter/httpx"
	"github.com/payhex/payhex/backend/internal/gateway"
	"github.com/payhex/payhex/backend/internal/kit"
)

// Minimal canonical ABIs parsed once at init via go-ethereum's standard accounts/abi package.
const payhexABIJSON = `[
  {"type":"function","name":"registry","inputs":[],"outputs":[{"type":"address"}],"stateMutability":"view"},
  {"type":"function","name":"owner","inputs":[],"outputs":[{"type":"address"}],"stateMutability":"view"},
  {"type":"function","name":"defaultVault","inputs":[],"outputs":[{"type":"address"}],"stateMutability":"view"},
  {"type":"function","name":"paused","inputs":[],"outputs":[{"type":"bool"}],"stateMutability":"view"},
  {"type":"function","name":"implementation","inputs":[],"outputs":[{"type":"address"}],"stateMutability":"view"},
  {"type":"function","name":"allowedTokens","inputs":[{"name":"token","type":"address"}],"outputs":[{"type":"bool"}],"stateMutability":"view"},
  {"type":"function","name":"canSweep","inputs":[{"name":"caller","type":"address"}],"outputs":[{"type":"bool"}],"stateMutability":"view"},
  {"type":"function","name":"resolve","inputs":[{"name":"appHash","type":"bytes32"},{"name":"token","type":"address"}],"outputs":[{"type":"address"}],"stateMutability":"view"},
  {"type":"function","name":"setToken","inputs":[{"name":"token","type":"address"},{"name":"allowed","type":"bool"}],"outputs":[],"stateMutability":"nonpayable"},
  {"type":"function","name":"setExecutor","inputs":[{"name":"executor","type":"address"},{"name":"allowed","type":"bool"}],"outputs":[],"stateMutability":"nonpayable"},
  {"type":"function","name":"batchSweep","inputs":[{"name":"appHash","type":"bytes32"},{"name":"token","type":"address"},{"name":"expectedVault","type":"address"},{"name":"userSalts","type":"bytes32[]"},{"name":"expectedAmounts","type":"uint256[]"}],"outputs":[],"stateMutability":"nonpayable"},
  {"type":"function","name":"balanceOf","inputs":[{"name":"account","type":"address"}],"outputs":[{"type":"uint256"}],"stateMutability":"view"},
  {"type":"function","name":"isSanctioned","inputs":[{"name":"addr","type":"address"}],"outputs":[{"type":"bool"}],"stateMutability":"view"},
  {"type":"event","name":"Transfer","inputs":[{"name":"from","type":"address","indexed":true},{"name":"to","type":"address","indexed":true},{"name":"value","type":"uint256","indexed":false}]},
  {"type":"event","name":"Swept","inputs":[{"name":"appHash","type":"bytes32","indexed":true},{"name":"receiver","type":"address","indexed":true},{"name":"token","type":"address","indexed":true},{"name":"vault","type":"address","indexed":false},{"name":"amount","type":"uint256","indexed":false}]}
]`

var (
	contractABI abi.ABI

	// EIP-1167 minimal proxy creation bytecode prefix & suffix (matches OpenZeppelin Clones.sol).
	eip1167Prefix = common.FromHex("3d602d80600a3d3981f3363d3d373d3d3d363d73")
	eip1167Suffix = common.FromHex("5af43d82803e903d91602b57fd5bf3")

	transferEventID common.Hash
	sweptEventID    common.Hash
)

func init() {
	parsed, err := abi.JSON(strings.NewReader(payhexABIJSON))
	if err != nil {
		panic("parse payhex ABI: " + err.Error())
	}
	contractABI = parsed
	transferEventID = contractABI.Events["Transfer"].ID
	sweptEventID = contractABI.Events["Swept"].ID
}

// Client implements gateway.EVMProvider using pure-Go go-ethereum (zero CGO) + SSRF-hardened httpx transport.
type Client struct {
	cfg    kit.Config
	hc     *httpx.Client
	chains []gateway.EVMChainSpec
	byCode map[string]chainConfig
}

func NewClient(cfg kit.Config) *Client {
	configs := defaultSupportedChains()
	chains := make([]gateway.EVMChainSpec, 0, len(configs))
	byCode := make(map[string]chainConfig, len(configs))
	for _, ch := range configs {
		chains = append(chains, ch.EVMChainSpec)
		byCode[ch.Code] = ch
	}
	return &Client{
		cfg: cfg, hc: httpx.New(15*time.Second, cfg.DevMode),
		chains: chains,
		byCode: byCode,
	}
}

func (c *Client) SupportedChains() []gateway.EVMChainSpec {
	out := make([]gateway.EVMChainSpec, len(c.chains))
	copy(out, c.chains)
	return out
}

func (c *Client) ChainSpec(code string) (gateway.EVMChainSpec, bool) {
	spec, ok := c.byCode[strings.ToLower(strings.TrimSpace(code))]
	return spec.EVMChainSpec, ok
}

func (c *Client) dial(ctx context.Context, rpcURL string) (*ethclient.Client, *rpc.Client, error) {
	raw, err := rpc.DialOptions(ctx, rpcURL, rpc.WithHTTPClient(c.hc.HTTPClient()))
	if err != nil {
		return nil, nil, fmt.Errorf("dial rpc: %s", kit.RedactSensitive(err.Error()))
	}
	return ethclient.NewClient(raw), raw, nil
}

func parseAddressStrict(raw string) (common.Address, error) {
	norm, ok := kit.NormalizeAddress(raw)
	if !ok {
		return common.Address{}, fmt.Errorf("invalid evm address %q", raw)
	}
	return common.HexToAddress(norm), nil
}

func parseHash32Strict(raw string) (common.Hash, error) {
	norm, ok := kit.NormalizeHex32(raw)
	if !ok {
		return common.Hash{}, fmt.Errorf("invalid bytes32 %q", raw)
	}
	return common.HexToHash(norm), nil
}

func parsePrivKeyECDSA(privHex string) (*ecdsa.PrivateKey, common.Address, error) {
	clean := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(privHex), "0x"), "0X")
	pk, err := crypto.HexToECDSA(clean)
	if err != nil {
		return nil, common.Address{}, fmt.Errorf("invalid 32-byte private key: %w", err)
	}
	return pk, crypto.PubkeyToAddress(pk.PublicKey), nil
}

func (c *Client) AddressFromPrivKey(privKeyHex string) (string, error) {
	_, addr, err := parsePrivKeyECDSA(privKeyHex)
	if err != nil {
		return "", err
	}
	return strings.ToLower(addr.Hex()), nil
}

// ComputeAppBoundSalt computes keccak256(abi.encode(appHash, userSalt)) matching ReceiverDeployer.computeSalt.
func ComputeAppBoundSalt(appHashHex, saltHex string) ([32]byte, error) {
	ah, err := parseHash32Strict(appHashHex)
	if err != nil {
		return [32]byte{}, fmt.Errorf("appHash: %w", err)
	}
	us, err := parseHash32Strict(saltHex)
	if err != nil {
		return [32]byte{}, fmt.Errorf("salt: %w", err)
	}
	var out [32]byte
	copy(out[:], crypto.Keccak256(ah.Bytes(), us.Bytes()))
	return out, nil
}

// PredictCreate2Receiver computes the counterfactual EIP-1167 Receiver clone address via go-ethereum crypto.CreateAddress2.
func PredictCreate2Receiver(deployerHex, implementationHex, appHashHex, saltHex string) (string, error) {
	deployer, err := parseAddressStrict(deployerHex)
	if err != nil {
		return "", fmt.Errorf("deployer: %w", err)
	}
	impl, err := parseAddressStrict(implementationHex)
	if err != nil {
		return "", fmt.Errorf("implementation: %w", err)
	}
	finalSalt, err := ComputeAppBoundSalt(appHashHex, saltHex)
	if err != nil {
		return "", err
	}
	initCode := make([]byte, 0, len(eip1167Prefix)+20+len(eip1167Suffix))
	initCode = append(initCode, eip1167Prefix...)
	initCode = append(initCode, impl.Bytes()...)
	initCode = append(initCode, eip1167Suffix...)
	addr := crypto.CreateAddress2(deployer, finalSalt, crypto.Keccak256(initCode))
	return strings.ToLower(addr.Hex()), nil
}

func (c *Client) PredictReceiverAddress(deployerHex, implementationHex, appHashHex, saltHex string) (string, error) {
	return PredictCreate2Receiver(deployerHex, implementationHex, appHashHex, saltHex)
}

// EncodeBatchSweepCall encodes ReceiverDeployer.batchSweep(bytes32,address,address,bytes32[],uint256[]) via go-ethereum accounts/abi.
func EncodeBatchSweepCall(deployerHex, appHashHex, tokenHex, vaultHex string, salts, amounts []string) (gateway.BatchSweepCall, error) {
	if len(salts) == 0 || len(salts) > 32 || len(amounts) != len(salts) {
		return gateway.BatchSweepCall{}, fmt.Errorf("batchSweep requires 1-32 salt/amount pairs")
	}
	depAddr, err := parseAddressStrict(deployerHex)
	if err != nil {
		return gateway.BatchSweepCall{}, err
	}
	ah, err := parseHash32Strict(appHashHex)
	if err != nil {
		return gateway.BatchSweepCall{}, err
	}
	tokAddr, err := parseAddressStrict(tokenHex)
	if err != nil {
		return gateway.BatchSweepCall{}, err
	}
	saltArr := make([][32]byte, 0, len(salts))
	cleanSalts := make([]string, 0, len(salts))
	for _, s := range salts {
		h, err := parseHash32Strict(s)
		if err != nil {
			return gateway.BatchSweepCall{}, err
		}
		saltArr = append(saltArr, h)
		cleanSalts = append(cleanSalts, strings.ToLower(h.Hex()))
	}
	vault, err := parseAddressStrict(vaultHex)
	if err != nil || vault == (common.Address{}) {
		return gateway.BatchSweepCall{}, fmt.Errorf("invalid sweep vault")
	}
	values := make([]*big.Int, len(amounts))
	for i, raw := range amounts {
		n, ok := new(big.Int).SetString(raw, 10)
		if !ok || n.Sign() <= 0 || n.BitLen() > 256 {
			return gateway.BatchSweepCall{}, fmt.Errorf("invalid sweep amount")
		}
		values[i] = n
	}
	data, err := contractABI.Pack("batchSweep", [32]byte(ah), tokAddr, vault, saltArr, values)
	if err != nil {
		return gateway.BatchSweepCall{}, err
	}
	return gateway.BatchSweepCall{
		ToAddress: strings.ToLower(depAddr.Hex()),
		Calldata:  hexutil.Encode(data),
		AppHash:   strings.ToLower(ah.Hex()),
		Token:     strings.ToLower(tokAddr.Hex()),
		UserSalts: cleanSalts, ExpectedVault: strings.ToLower(vault.Hex()), ExpectedAmounts: amounts,
	}, nil
}

func (c *Client) EncodeBatchSweep(deployerHex, appHashHex, tokenHex, vaultHex string, salts, amounts []string) (gateway.BatchSweepCall, error) {
	return EncodeBatchSweepCall(deployerHex, appHashHex, tokenHex, vaultHex, salts, amounts)
}

func (c *Client) LatestBlock(ctx context.Context, rpcURL string) (uint64, string, error) {
	ec, raw, err := c.dial(ctx, rpcURL)
	if err != nil {
		return 0, "", err
	}
	defer raw.Close()
	hdr, err := ec.HeaderByNumber(ctx, nil)
	if err != nil {
		return 0, "", fmt.Errorf("latest header: %s", kit.RedactSensitive(err.Error()))
	}
	return hdr.Number.Uint64(), strings.ToLower(hdr.Hash().Hex()), nil
}

func (c *Client) BlockHashByNumber(ctx context.Context, rpcURL string, blockNum uint64) (string, error) {
	ec, raw, err := c.dial(ctx, rpcURL)
	if err != nil {
		return "", err
	}
	defer raw.Close()
	hdr, err := ec.HeaderByNumber(ctx, new(big.Int).SetUint64(blockNum))
	if err != nil {
		return "", fmt.Errorf("block %d header: %s", blockNum, kit.RedactSensitive(err.Error()))
	}
	return strings.ToLower(hdr.Hash().Hex()), nil
}

func parseTransferLog(spec gateway.EVMChainSpec, tokenByAddr map[common.Address]gateway.EVMTokenSpec, latestBlock uint64, lg types.Log) (gateway.OnChainTransfer, bool) {
	if lg.Removed || len(lg.Topics) != 3 || len(lg.Data) != 32 || lg.Topics[0] != transferEventID {
		return gateway.OnChainTransfer{}, false
	}
	tk, ok := tokenByAddr[lg.Address]
	if !ok {
		return gateway.OnChainTransfer{}, false
	}
	amtBig := new(big.Int).SetBytes(lg.Data)
	if amtBig.Sign() <= 0 {
		return gateway.OnChainTransfer{}, false
	}
	rawAmount := amtBig.String()
	microUSD, err := kit.RawTokenToMicroUSD(rawAmount, tk.Decimals)
	if err != nil {
		return gateway.OnChainTransfer{}, false
	}
	var conf int64
	if latestBlock >= lg.BlockNumber {
		conf = int64(latestBlock-lg.BlockNumber) + 1
	}
	fromAddr := common.BytesToAddress(lg.Topics[1].Bytes())
	toAddr := common.BytesToAddress(lg.Topics[2].Bytes())
	return gateway.OnChainTransfer{
		Chain:          spec.Code,
		TxHash:         strings.ToLower(lg.TxHash.Hex()),
		LogIndex:       uint64(lg.Index),
		BlockNumber:    lg.BlockNumber,
		BlockHash:      strings.ToLower(lg.BlockHash.Hex()),
		Confirmations:  conf,
		TokenSymbol:    tk.Symbol,
		TokenContract:  tk.Contract,
		FromAddress:    strings.ToLower(fromAddr.Hex()),
		ToAddress:      strings.ToLower(toAddr.Hex()),
		RawAmount:      rawAmount,
		AmountMicroUSD: microUSD,
	}, true
}

// ScanTransfers scans ERC-20 Transfer logs in bounded block & address chunks.
// Above 1,000 watched addresses, it switches automatically to full-contract scans using
// smaller block ranges and a receiver set to avoid RPC fan-out.
func (c *Client) ScanTransfers(
	ctx context.Context,
	spec gateway.EVMChainSpec,
	rpcURL string,
	fromBlock, toBlock, latestBlock uint64,
	watchAddrs []string,
) ([]gateway.OnChainTransfer, error) {
	if len(watchAddrs) == 0 || fromBlock > toBlock {
		return nil, nil
	}
	ec, raw, err := c.dial(ctx, rpcURL)
	if err != nil {
		return nil, err
	}
	defer raw.Close()

	tokenByAddr := make(map[common.Address]gateway.EVMTokenSpec, len(spec.Tokens))
	contracts := make([]common.Address, 0, len(spec.Tokens))
	for _, tk := range spec.Tokens {
		addr := common.HexToAddress(tk.Contract)
		tokenByAddr[addr] = tk
		contracts = append(contracts, addr)
	}

	const memoryFilterThreshold = 1000
	var watchSet map[string]struct{}
	chunkBlocks := uint64(500)
	if len(watchAddrs) > memoryFilterThreshold {
		watchSet = make(map[string]struct{}, len(watchAddrs))
		for _, a := range watchAddrs {
			if norm, ok := kit.NormalizeAddress(a); ok {
				watchSet[norm] = struct{}{}
			}
		}
		chunkBlocks = c.byCode[spec.Code].ContractScanChunkBlocks
		if chunkBlocks == 0 {
			return nil, fmt.Errorf("unsupported chain %q", spec.Code)
		}
	}
	const maxAddrs = 500

	var out []gateway.OnChainTransfer
	for startBlk := fromBlock; startBlk <= toBlock; startBlk += chunkBlocks {
		endBlk := min(startBlk+chunkBlocks-1, toBlock)
		if watchSet != nil {
			logs, err := filterLogsAdaptive(ctx, ec, contracts, nil, startBlk, endBlk)
			if err != nil {
				return nil, err
			}
			for _, lg := range logs {
				if tx, ok := parseTransferLog(spec, tokenByAddr, latestBlock, lg); ok {
					if _, matched := watchSet[tx.ToAddress]; matched {
						out = append(out, tx)
					}
				}
			}
			continue
		}
		for i := 0; i < len(watchAddrs); i += maxAddrs {
			j := min(i+maxAddrs, len(watchAddrs))
			toTopics := make([]common.Hash, 0, j-i)
			for _, a := range watchAddrs[i:j] {
				toTopics = append(toTopics, common.BytesToHash(common.HexToAddress(a).Bytes()))
			}
			logs, err := filterLogsAdaptive(ctx, ec, contracts, toTopics, startBlk, endBlk)
			if err != nil {
				return nil, err
			}
			for _, lg := range logs {
				if tx, ok := parseTransferLog(spec, tokenByAddr, latestBlock, lg); ok {
					out = append(out, tx)
				}
			}
		}
	}
	return out, nil
}

func isRangeLimitError(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	for _, kw := range []string{
		"range", "limit", "exceed", "too many", "too large",
		"max block", "block span", "10000", "payload", "more than",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func filterLogsAdaptive(
	ctx context.Context,
	ec *ethclient.Client,
	contracts []common.Address,
	toTopics []common.Hash,
	startBlk, endBlk uint64,
) ([]types.Log, error) {
	topics := [][]common.Hash{{transferEventID}}
	if len(toTopics) > 0 {
		topics = [][]common.Hash{{transferEventID}, nil, toTopics}
	}
	logs, err := ec.FilterLogs(ctx, ethereum.FilterQuery{
		FromBlock: new(big.Int).SetUint64(startBlk),
		ToBlock:   new(big.Int).SetUint64(endBlk),
		Addresses: contracts,
		Topics:    topics,
	})
	if err != nil {
		if endBlk > startBlk && isRangeLimitError(err) {
			mid := startBlk + (endBlk-startBlk)/2
			left, lErr := filterLogsAdaptive(ctx, ec, contracts, toTopics, startBlk, mid)
			if lErr != nil {
				return nil, lErr
			}
			right, rErr := filterLogsAdaptive(ctx, ec, contracts, toTopics, mid+1, endBlk)
			if rErr != nil {
				return nil, rErr
			}
			return append(left, right...), nil
		}
		return nil, fmt.Errorf("filterLogs [%d..%d]: %s", startBlk, endBlk, kit.RedactSensitive(err.Error()))
	}
	return logs, nil
}

type verifiedTransferReceipt struct {
	BlockNumber   uint64
	BlockHash     string
	Success       bool
	Confirmations int64
	Transfers     []gateway.OnChainTransfer
}

func (c *Client) verifyTransferReceipt(ctx context.Context, spec gateway.EVMChainSpec, rpcURL, txHash string) (verifiedTransferReceipt, error) {
	var res verifiedTransferReceipt
	hash, err := parseHash32Strict(txHash)
	if err != nil {
		return res, err
	}
	ec, raw, err := c.dial(ctx, rpcURL)
	if err != nil {
		return res, err
	}
	defer raw.Close()

	rec, latest, err := canonicalReceipt(ctx, ec, hash, spec.MinConfirmations)
	if err != nil {
		return res, err
	}
	res = verifiedTransferReceipt{
		BlockNumber:   rec.BlockNumber.Uint64(),
		BlockHash:     strings.ToLower(rec.BlockHash.Hex()),
		Success:       rec.Status == types.ReceiptStatusSuccessful,
		Confirmations: int64(latest - rec.BlockNumber.Uint64() + 1),
	}
	if !res.Success {
		return res, nil
	}
	tokenByAddr := make(map[common.Address]gateway.EVMTokenSpec, len(spec.Tokens))
	for _, tk := range spec.Tokens {
		tokenByAddr[common.HexToAddress(tk.Contract)] = tk
	}
	for _, lg := range rec.Logs {
		if lg == nil {
			continue
		}
		if tx, ok := parseTransferLog(spec, tokenByAddr, latest, *lg); ok {
			res.Transfers = append(res.Transfers, tx)
		}
	}
	return res, nil
}

func callContract(ctx context.Context, ec *ethclient.Client, to common.Address, method string, args ...any) ([]any, error) {
	data, err := contractABI.Pack(method, args...)
	if err != nil {
		return nil, err
	}
	res, err := ec.CallContract(ctx, ethereum.CallMsg{To: &to, Data: data}, nil)
	if err != nil {
		return nil, fmt.Errorf("call %s: %s", method, kit.RedactSensitive(err.Error()))
	}
	return contractABI.Unpack(method, res)
}

func (c *Client) IsSanctioned(ctx context.Context, rpcURL, oracleHex, addrHex string) (bool, error) {
	oracle, err := parseAddressStrict(oracleHex)
	if err != nil {
		return false, err
	}
	target, err := parseAddressStrict(addrHex)
	if err != nil {
		return false, err
	}
	ec, raw, err := c.dial(ctx, rpcURL)
	if err != nil {
		return false, err
	}
	defer raw.Close()
	vals, err := callContract(ctx, ec, oracle, "isSanctioned", target)
	if err != nil || len(vals) == 0 {
		return false, fmt.Errorf("sanctions oracle unavailable")
	}
	b, ok := vals[0].(bool)
	if !ok {
		return false, fmt.Errorf("unexpected isSanctioned return type")
	}
	return b, nil
}

// InspectChainContract performs pure read-only on-chain inspection + Safe Transaction Builder governance JSON export.
func (c *Client) InspectChainContract(
	ctx context.Context,
	spec gateway.EVMChainSpec,
	rpcURL, registryHex, deployerHex, implHex, expectedOwnerHex, executorHex string,
) gateway.ChainContractStatus {
	tokens := make([]gateway.TokenWhitelistStatus, 0, len(spec.Tokens))
	for _, tk := range spec.Tokens {
		tokens = append(tokens, gateway.TokenWhitelistStatus{
			Symbol:   tk.Symbol,
			Contract: tk.ChecksumContract,
		})
	}
	st := gateway.ChainContractStatus{
		ChainCode:             spec.Code,
		ChainID:               spec.ChainID,
		DisplayName:           spec.DisplayName,
		ExplorerBaseURL:       spec.ExplorerBaseURL,
		RegistryAddress:       kit.EIP55Checksum(registryHex),
		DeployerAddress:       kit.EIP55Checksum(deployerHex),
		ImplementationAddress: kit.EIP55Checksum(implHex),
		Tokens:                tokens,
	}
	if strings.TrimSpace(rpcURL) == "" {
		st.Error = "No RPC configured"
		return st
	}
	regAddr, err := parseAddressStrict(registryHex)
	if err != nil {
		st.Error = err.Error()
		return st
	}
	depAddr, err := parseAddressStrict(deployerHex)
	if err != nil {
		st.Error = err.Error()
		return st
	}
	ec, raw, err := c.dial(ctx, rpcURL)
	if err != nil {
		st.Error = err.Error()
		return st
	}
	defer raw.Close()

	cid, err := ec.ChainID(ctx)
	if err != nil {
		st.Error = "eth_chainId failed: " + kit.RedactSensitive(err.Error())
		return st
	}
	if !cid.IsUint64() || cid.Uint64() != spec.ChainID {
		st.Error = gateway.ErrRPCDisagreement.Error()
		return st
	}

	binding, err := callContract(ctx, ec, depAddr, "registry")
	if err != nil || len(binding) != 1 || binding[0].(common.Address) != regAddr {
		st.Error = "deployer registry mismatch or unavailable"
		return st
	}
	ownerVals, err := callContract(ctx, ec, regAddr, "owner")
	if err != nil || len(ownerVals) == 0 {
		msg := "empty result"
		if err != nil {
			msg = kit.RedactSensitive(err.Error())
		}
		st.Error = fmt.Sprintf("owner() failed: %s", msg)
		return st
	}
	ownerAddr := ownerVals[0].(common.Address)
	st.OnChainOwner = ownerAddr.Hex()
	expOwner, _ := kit.NormalizeAddress(expectedOwnerHex)
	st.OwnerMatches = expOwner != "" && strings.EqualFold(st.OnChainOwner, expOwner)

	if vaultVals, vErr := callContract(ctx, ec, regAddr, "defaultVault"); vErr == nil && len(vaultVals) > 0 {
		st.OnChainDefaultVault = vaultVals[0].(common.Address).Hex()
	} else {
		st.Error = "default vault unavailable"
		return st
	}
	if pausedVals, pErr := callContract(ctx, ec, regAddr, "paused"); pErr == nil && len(pausedVals) > 0 {
		st.Paused = pausedVals[0].(bool)
	} else {
		st.Error = "pause status unavailable"
		return st
	}
	if strings.TrimSpace(executorHex) != "" {
		if exAddr, exErr := parseAddressStrict(executorHex); exErr == nil {
			if canVals, cErr := callContract(ctx, ec, regAddr, "canSweep", exAddr); cErr == nil && len(canVals) > 0 {
				st.ExecutorAuthorized = canVals[0].(bool)
			}
		}
	} else {
		st.ExecutorAuthorized = true // zero-hot-key mode uses Safe owner
	}

	implVals, err := callContract(ctx, ec, depAddr, "implementation")
	if err != nil || len(implVals) == 0 {
		msg := "empty result"
		if err != nil {
			msg = kit.RedactSensitive(err.Error())
		}
		st.Error = fmt.Sprintf("implementation() failed: %s", msg)
		return st
	}
	onChainImpl := strings.ToLower(implVals[0].(common.Address).Hex())
	expImpl, _ := kit.NormalizeAddress(implHex)
	st.ImplementationMatches = expImpl != "" && strings.EqualFold(onChainImpl, expImpl)
	allAllowed := len(spec.Tokens) > 0
	for i, tk := range spec.Tokens {
		vals, aErr := callContract(ctx, ec, regAddr, "allowedTokens", common.HexToAddress(tk.Contract))
		if aErr != nil || len(vals) == 0 {
			msg := "empty result"
			if aErr != nil {
				msg = kit.RedactSensitive(aErr.Error())
			}
			st.Error = fmt.Sprintf("allowedTokens(%s) failed: %s", tk.Symbol, msg)
			return st
		}
		allowed := vals[0].(bool)
		st.Tokens[i].Allowed = allowed
		if !allowed {
			allAllowed = false
		}
	}
	st.AllTokensWhitelisted = allAllowed

	if batch, bErr := BuildSafeGovernanceBatch(spec, registryHex, executorHex); bErr == nil {
		if b, mErr := json.MarshalIndent(batch, "", "  "); mErr == nil {
			st.SafeGovernanceJSON = string(b)
		}
	}
	return st
}

func (c *Client) ResolveVault(ctx context.Context, rpcURL, registryHex, appHashHex, tokenHex string) (string, error) {
	regAddr, err := parseAddressStrict(registryHex)
	if err != nil {
		return "", err
	}
	ah, err := parseHash32Strict(appHashHex)
	if err != nil {
		return "", err
	}
	tokAddr, err := parseAddressStrict(tokenHex)
	if err != nil {
		return "", err
	}
	ec, raw, err := c.dial(ctx, rpcURL)
	if err != nil {
		return "", err
	}
	defer raw.Close()
	vals, err := callContract(ctx, ec, regAddr, "resolve", [32]byte(ah), tokAddr)
	if err != nil || len(vals) == 0 {
		return "", err
	}
	return strings.ToLower(vals[0].(common.Address).Hex()), nil
}

// suggestEIP1559Fees computes (priorityFee, maxFee) using standard 2*baseFee + priorityFee
// with a 1.2x safety buffer and gasPrice fallback.
func suggestEIP1559Fees(ctx context.Context, ec *ethclient.Client) (priorityFee *big.Int, maxFee *big.Int, err error) {
	gp, err := ec.SuggestGasPrice(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("gasPrice: %s", kit.RedactSensitive(err.Error()))
	}
	paddedGP := new(big.Int).Div(new(big.Int).Mul(gp, big.NewInt(12)), big.NewInt(10))
	if paddedGP.Sign() <= 0 {
		paddedGP = big.NewInt(1_000_000_000) // 1 gwei floor
	}
	if tip, tErr := ec.SuggestGasTipCap(ctx); tErr == nil && tip != nil && tip.Sign() > 0 {
		priorityFee = new(big.Int).Div(new(big.Int).Mul(tip, big.NewInt(12)), big.NewInt(10))
	} else {
		priorityFee = new(big.Int).Set(paddedGP)
	}
	maxFee = new(big.Int).Set(paddedGP)
	if hdr, hErr := ec.HeaderByNumber(ctx, nil); hErr == nil && hdr != nil && hdr.BaseFee != nil && hdr.BaseFee.Sign() > 0 {
		eip1559Max := new(big.Int).Add(new(big.Int).Mul(hdr.BaseFee, big.NewInt(2)), priorityFee)
		if eip1559Max.Cmp(maxFee) > 0 {
			maxFee = eip1559Max
		}
	} else if priorityFee.Cmp(maxFee) > 0 {
		maxFee = new(big.Int).Set(priorityFee)
	}
	if priorityFee.Cmp(maxFee) > 0 {
		priorityFee = new(big.Int).Set(maxFee)
	}
	return priorityFee, maxFee, nil
}

func (c *Client) EstimateBatchSweep(ctx context.Context, rpcURL, fromHex string, call gateway.BatchSweepCall) (uint64, string, error) {
	fromAddr, err := parseAddressStrict(fromHex)
	if err != nil {
		return 0, "", err
	}
	toAddr, err := parseAddressStrict(call.ToAddress)
	if err != nil {
		return 0, "", err
	}
	data, err := hexutil.Decode(call.Calldata)
	if err != nil {
		return 0, "", err
	}
	ec, raw, err := c.dial(ctx, rpcURL)
	if err != nil {
		return 0, "", err
	}
	defer raw.Close()

	estGas, err := ec.EstimateGas(ctx, ethereum.CallMsg{
		From: fromAddr,
		To:   &toAddr,
		Data: data,
	})
	if err != nil {
		return 0, "", fmt.Errorf("estimateGas: %s", kit.RedactSensitive(err.Error()))
	}
	paddedGas := estGas + estGas/5 + 25_000
	_, maxFee, err := suggestEIP1559Fees(ctx, ec)
	if err != nil {
		return 0, "", err
	}
	return paddedGas, maxFee.String(), nil
}

// executorNonces queries both latest (confirmed) and pending nonces for a dedicated executor address.
func (c *Client) executorNonces(ctx context.Context, rpcURL, addrHex string) (latest, pending uint64, err error) {
	addr, err := parseAddressStrict(addrHex)
	if err != nil {
		return 0, 0, err
	}
	ec, raw, err := c.dial(ctx, rpcURL)
	if err != nil {
		return 0, 0, err
	}
	defer raw.Close()
	latest, err = ec.NonceAt(ctx, addr, nil)
	if err != nil {
		return 0, 0, fmt.Errorf("latest nonce: %s", kit.RedactSensitive(err.Error()))
	}
	pending, err = ec.PendingNonceAt(ctx, addr)
	if err != nil {
		return 0, 0, fmt.Errorf("pending nonce: %s", kit.RedactSensitive(err.Error()))
	}
	return latest, pending, nil
}

// PrepareBatchSweep locally signs an EIP-1559 transaction with an explicitly verified nonce.
func (c *Client) PrepareBatchSweep(
	ctx context.Context,
	spec gateway.EVMChainSpec,
	rpcURL, privKeyHex string,
	call gateway.BatchSweepCall,
	nonce uint64,
	gasLimit uint64,
	gasPriceWei string,
) (gateway.SignedSweepTx, error) {
	pk, _, err := parsePrivKeyECDSA(privKeyHex)
	if err != nil {
		return gateway.SignedSweepTx{}, err
	}
	toAddr, err := parseAddressStrict(call.ToAddress)
	if err != nil {
		return gateway.SignedSweepTx{}, err
	}
	data, err := hexutil.Decode(call.Calldata)
	if err != nil {
		return gateway.SignedSweepTx{}, err
	}
	maxFee, ok := new(big.Int).SetString(strings.TrimSpace(gasPriceWei), 10)
	if !ok || maxFee.Sign() <= 0 {
		return gateway.SignedSweepTx{}, fmt.Errorf("invalid gasPriceWei")
	}

	ec, raw, err := c.dial(ctx, rpcURL)
	if err != nil {
		return gateway.SignedSweepTx{}, err
	}
	defer raw.Close()

	priorityFee := new(big.Int).Set(maxFee)
	if sugTip, _, fErr := suggestEIP1559Fees(ctx, ec); fErr == nil && sugTip != nil && sugTip.Sign() > 0 {
		priorityFee = sugTip
	}
	if priorityFee.Cmp(maxFee) > 0 {
		priorityFee = new(big.Int).Set(maxFee)
	}

	chainID := new(big.Int).SetUint64(spec.ChainID)
	tx := types.NewTx(&types.DynamicFeeTx{
		ChainID:   chainID,
		Nonce:     nonce,
		GasTipCap: priorityFee,
		GasFeeCap: maxFee,
		Gas:       gasLimit,
		To:        &toAddr,
		Value:     big.NewInt(0),
		Data:      data,
	})
	signedTx, err := types.SignTx(tx, types.LatestSignerForChainID(chainID), pk)
	if err != nil {
		return gateway.SignedSweepTx{}, err
	}
	rawBytes, err := signedTx.MarshalBinary()
	if err != nil {
		return gateway.SignedSweepTx{}, err
	}
	return gateway.SignedSweepTx{
		TxHash:   strings.ToLower(signedTx.Hash().Hex()),
		RawTxHex: "0x" + hex.EncodeToString(rawBytes),
		Nonce:    nonce,
	}, nil
}

func (c *Client) SendRawTransaction(ctx context.Context, rpcURL, rawTxHex string) (string, error) {
	_, raw, err := c.dial(ctx, rpcURL)
	if err != nil {
		return "", err
	}
	defer raw.Close()
	var sentHash string
	if err := raw.CallContext(ctx, &sentHash, "eth_sendRawTransaction", rawTxHex); err != nil {
		return "", fmt.Errorf("sendRawTransaction: %s", kit.RedactSensitive(err.Error()))
	}
	return strings.ToLower(strings.TrimSpace(sentHash)), nil
}

func canonicalReceipt(ctx context.Context, ec *ethclient.Client, hash common.Hash, minDepth int64) (*types.Receipt, uint64, error) {
	rec, err := ec.TransactionReceipt(ctx, hash)
	if err != nil {
		return nil, 0, err
	}
	if rec.TxHash != hash || rec.BlockNumber == nil || !rec.BlockNumber.IsUint64() || rec.Status > 1 || rec.BlockHash == (common.Hash{}) {
		return nil, 0, gateway.ErrRPCDisagreement
	}
	latest, err := ec.BlockNumber(ctx)
	if err != nil {
		return nil, 0, err
	}
	if latest < rec.BlockNumber.Uint64() {
		return nil, 0, fmt.Errorf("head behind receipt")
	}
	conflict := gateway.ErrRPCDisagreement
	if int64(latest-rec.BlockNumber.Uint64()+1) < minDepth {
		conflict = errUnstable
	}
	header, err := ec.HeaderByNumber(ctx, rec.BlockNumber)
	if err != nil {
		return nil, 0, err
	}
	if header.Hash() != rec.BlockHash {
		return nil, 0, conflict
	}
	for i, lg := range rec.Logs {
		if lg == nil || lg.Removed || lg.BlockHash != rec.BlockHash || lg.BlockNumber != rec.BlockNumber.Uint64() || lg.TxHash != hash || (i > 0 && rec.Logs[i-1].Index >= lg.Index) {
			return nil, 0, conflict
		}
	}
	return rec, latest, nil
}

func (c *Client) receipt(ctx context.Context, spec gateway.EVMChainSpec, endpoint, hashHex string) (gateway.TxReceiptStatus, error) {
	var out gateway.TxReceiptStatus
	hash, err := parseHash32Strict(hashHex)
	if err != nil {
		return out, err
	}
	ec, raw, err := c.dial(ctx, endpoint)
	if err != nil {
		return out, err
	}
	defer raw.Close()
	rec, head, err := canonicalReceipt(ctx, ec, hash, spec.MinConfirmations)
	if err != nil {
		return out, err
	}
	tx, pending, err := ec.TransactionByHash(ctx, hash)
	if err != nil {
		return out, err
	}
	if pending || int64(head-rec.BlockNumber.Uint64()+1) < spec.MinConfirmations {
		return out, errUnstable
	}
	if tx.Hash() != hash {
		return out, gateway.ErrRPCDisagreement
	}
	sender, err := types.Sender(types.LatestSignerForChainID(new(big.Int).SetUint64(spec.ChainID)), tx)
	if err != nil {
		return out, err
	}
	out = gateway.TxReceiptStatus{Found: true, Success: rec.Status == types.ReceiptStatusSuccessful, BlockNumber: rec.BlockNumber.Uint64(), BlockHash: strings.ToLower(rec.BlockHash.Hex()), Sender: strings.ToLower(sender.Hex()), Nonce: tx.Nonce(), Confirmations: int64(head - rec.BlockNumber.Uint64() + 1)}
	if tx.To() != nil {
		out.To = strings.ToLower(tx.To().Hex())
	}
	out.RawValue = tx.Value().String()
	out.Input = hexutil.Encode(tx.Data())
	out.LogCount = len(rec.Logs)
	// Ignore optional RPC metadata and hash the ordered consensus log payloads.
	payload, err := rlp.EncodeToBytes(rec.Logs)
	if err != nil {
		return out, err
	}
	out.LogsHash = strings.ToLower(crypto.Keccak256Hash(payload).Hex())
	dep, _ := c.cfg.DeploymentForChain(spec.Code)
	deployer := common.HexToAddress(dep.ReceiverDeployer)
	for _, lg := range rec.Logs {
		if lg.Address != deployer || len(lg.Topics) == 0 || lg.Topics[0] != sweptEventID {
			continue
		}
		if len(lg.Topics) != 4 || len(lg.Data) != 64 {
			return out, gateway.ErrRPCDisagreement
		}
		values, err := contractABI.Events["Swept"].Inputs.NonIndexed().Unpack(lg.Data)
		if err != nil || len(values) != 2 {
			return out, gateway.ErrRPCDisagreement
		}
		out.SweptEvents = append(out.SweptEvents, gateway.SweptLogEvent{
			LogIndex: uint64(lg.Index), Deployer: strings.ToLower(lg.Address.Hex()), AppHash: strings.ToLower(lg.Topics[1].Hex()),
			Receiver: strings.ToLower(common.BytesToAddress(lg.Topics[2].Bytes()).Hex()),
			Token:    strings.ToLower(common.BytesToAddress(lg.Topics[3].Bytes()).Hex()),
			Vault:    strings.ToLower(values[0].(common.Address).Hex()), Amount: values[1].(*big.Int).String(),
		})
	}
	return out, nil
}

func (c *Client) NativeBalanceWei(ctx context.Context, rpcURL, addrHex string) (string, error) {
	addr, err := parseAddressStrict(addrHex)
	if err != nil {
		return "0", err
	}
	ec, raw, err := c.dial(ctx, rpcURL)
	if err != nil {
		return "0", err
	}
	defer raw.Close()
	bal, err := ec.BalanceAt(ctx, addr, nil)
	if err != nil {
		return "0", fmt.Errorf("balanceAt: %s", kit.RedactSensitive(err.Error()))
	}
	return bal.String(), nil
}

func (c *Client) TokenBalanceRaw(ctx context.Context, rpcURL, tokenContractHex, holderHex string) (string, error) {
	tokAddr, err := parseAddressStrict(tokenContractHex)
	if err != nil {
		return "0", err
	}
	holderAddr, err := parseAddressStrict(holderHex)
	if err != nil {
		return "0", err
	}
	ec, raw, err := c.dial(ctx, rpcURL)
	if err != nil {
		return "0", err
	}
	defer raw.Close()
	vals, err := callContract(ctx, ec, tokAddr, "balanceOf", holderAddr)
	if err != nil || len(vals) == 0 {
		return "0", err
	}
	return vals[0].(*big.Int).String(), nil
}
