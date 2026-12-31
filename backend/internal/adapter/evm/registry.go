package evm

import (
	"strings"

	"github.com/payhex/payhex/backend/internal/gateway"
	"github.com/payhex/payhex/backend/internal/kit"
)

const (
	// NickCreate2FactoryHex is the deterministic CREATE2 deployer factory present on all major EVM chains.
	NickCreate2FactoryHex = "0x4e59b44847b379578588920ca78fbf26c0b4956c"

	// ChainalysisSanctionsOracleHex is the official free on-chain OFAC Sanctions Oracle
	// deployed deterministically across BSC, Arbitrum One, and Polygon PoS (not natively on Base).
	ChainalysisSanctionsOracleHex = "0x40c57923924b5c5c5455c48d93317139addac8fb"

	// Immutable official verified native stablecoin contracts (never admin-editable).
	BSCUSDTContractHex      = "0x55d398326f99059ff775485246999027b3197955" // BSC BEP20 USDT (18 decimals)
	ArbitrumUSDTContractHex = "0xfd086bc7cd5c481dcc9c85ebe478a1c0b69fcbb9" // Arbitrum One Official USDT / USDt0 (6 decimals)
	ArbitrumUSDCContractHex = "0xaf88d065e77c8cc2239327c5edb3a432268e5831" // Arbitrum One Circle Native USDC (6 decimals)
	BaseUSDCContractHex     = "0x833589fcd6edb6e08f4c7c32d4f71b54bda02913" // Base Circle Native USDC (6 decimals)
	PolygonUSDTContractHex  = "0xc2132d05d31c914a87c6611c10748aeb04b58e8f" // Polygon PoS Official USDT / USDt0 (6 decimals)
	PolygonUSDCContractHex  = "0x3c499c542cef5e3811e1192ce70d8cc03d5c3359" // Polygon PoS Circle Native USDC (6 decimals)
)

func tokenSpec(symbol, contractHex string, decimals uint8) gateway.EVMTokenSpec {
	checksum := kit.EIP55Checksum(contractHex)
	return gateway.EVMTokenSpec{
		Symbol:           symbol,
		Contract:         strings.ToLower(checksum),
		ChecksumContract: checksum,
		Decimals:         decimals,
	}
}

type chainConfig struct {
	gateway.EVMChainSpec
	SanctionsOracleHex                                                                  string
	MaxBlocksPerTick, ContractScanChunkBlocks, InitialLookbackBlocks, ScanOverlapBlocks uint64
	MaxSweepFeeWei, LowGasWarnWei                                                       string
}

func defaultSupportedChains() []chainConfig {
	return []chainConfig{
		{
			EVMChainSpec: gateway.EVMChainSpec{
				Code:                gateway.ChainBSC,
				ChainID:             56,
				DisplayName:         "BNB Smart Chain",
				NetworkStandard:     "BEP20",
				ExchangeNetworkHint: "BNB Smart Chain (BEP20)",
				EstimatedArrival:    "~1–2 min",
				Recommended:         true,
				ExplorerBaseURL:     "https://bscscan.com",
				MinConfirmations:    15,
				NativeSymbol:        "BNB",
				Tokens: []gateway.EVMTokenSpec{
					tokenSpec(gateway.TokenUSDT, BSCUSDTContractHex, 18),
				},
			},
			SanctionsOracleHex:      ChainalysisSanctionsOracleHex,
			MaxBlocksPerTick:        2000,
			ContractScanChunkBlocks: 80,
			InitialLookbackBlocks:   200,
			ScanOverlapBlocks:       30,
			MaxSweepFeeWei:          "5000000000000000",  // 0.005 BNB ceiling per sweep batch
			LowGasWarnWei:           "15000000000000000", // warn below 0.015 BNB
		},
		{
			EVMChainSpec: gateway.EVMChainSpec{
				Code:                gateway.ChainArbitrum,
				ChainID:             42161,
				DisplayName:         "Arbitrum One",
				NetworkStandard:     "Arbitrum",
				ExchangeNetworkHint: "Arbitrum One",
				EstimatedArrival:    "~1–2 min",
				Recommended:         false,
				ExplorerBaseURL:     "https://arbiscan.io",
				MinConfirmations:    120,
				NativeSymbol:        "ETH",
				Tokens: []gateway.EVMTokenSpec{
					tokenSpec(gateway.TokenUSDT, ArbitrumUSDTContractHex, 6),
					tokenSpec(gateway.TokenUSDC, ArbitrumUSDCContractHex, 6),
				},
			},
			SanctionsOracleHex:      ChainalysisSanctionsOracleHex,
			MaxBlocksPerTick:        6000,
			ContractScanChunkBlocks: 200,
			InitialLookbackBlocks:   800,
			ScanOverlapBlocks:       120,
			MaxSweepFeeWei:          "1000000000000000", // 0.001 ETH ceiling per sweep batch
			LowGasWarnWei:           "3000000000000000", // warn below 0.003 ETH
		},
		{
			EVMChainSpec: gateway.EVMChainSpec{
				Code:                gateway.ChainBase,
				ChainID:             8453,
				DisplayName:         "Base",
				NetworkStandard:     "Base",
				ExchangeNetworkHint: "Base",
				EstimatedArrival:    "~1–2 min",
				Recommended:         false,
				ExplorerBaseURL:     "https://basescan.org",
				MinConfirmations:    15,
				NativeSymbol:        "ETH",
				Tokens: []gateway.EVMTokenSpec{
					tokenSpec(gateway.TokenUSDC, BaseUSDCContractHex, 6),
				},
			},
			SanctionsOracleHex:      "", // cross-chain oracle fallback to Arbitrum/BSC/Polygon
			MaxBlocksPerTick:        2000,
			ContractScanChunkBlocks: 100,
			InitialLookbackBlocks:   300,
			ScanOverlapBlocks:       30,
			MaxSweepFeeWei:          "1000000000000000", // 0.001 ETH ceiling per sweep batch
			LowGasWarnWei:           "3000000000000000", // warn below 0.003 ETH
		},
		{
			EVMChainSpec: gateway.EVMChainSpec{
				Code:                gateway.ChainPolygon,
				ChainID:             137,
				DisplayName:         "Polygon PoS",
				NetworkStandard:     "Polygon",
				ExchangeNetworkHint: "Polygon (POL)",
				EstimatedArrival:    "~2–4 min",
				Recommended:         false,
				ExplorerBaseURL:     "https://polygonscan.com",
				MinConfirmations:    64,
				NativeSymbol:        "POL",
				Tokens: []gateway.EVMTokenSpec{
					tokenSpec(gateway.TokenUSDT, PolygonUSDTContractHex, 6),
					tokenSpec(gateway.TokenUSDC, PolygonUSDCContractHex, 6),
				},
			},
			SanctionsOracleHex:      ChainalysisSanctionsOracleHex,
			MaxBlocksPerTick:        2000,
			ContractScanChunkBlocks: 100,
			InitialLookbackBlocks:   300,
			ScanOverlapBlocks:       64,
			MaxSweepFeeWei:          "2000000000000000000", // 2.0 POL ceiling per sweep batch
			LowGasWarnWei:           "5000000000000000000", // warn below 5.0 POL
		},
	}
}

func (c *Client) SanctionsOracle(code string) string { return c.byCode[code].SanctionsOracleHex }
