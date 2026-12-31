// SPDX-License-Identifier: MIT
pragma solidity ^0.8.28;

import {Script, console2} from "forge-std/Script.sol";
import {ERC20} from "@openzeppelin/contracts/token/ERC20/ERC20.sol";
import {VaultRegistry, ReceiverDeployer} from "../src/PayHex.sol";

contract DevStablecoin is ERC20 {
    uint8 private immutable _dec;

    constructor(string memory name_, string memory symbol_, uint8 dec_) ERC20(name_, symbol_) {
        _dec = dec_;
    }

    function decimals() public view override returns (uint8) {
        return _dec;
    }

    function mint(address to, uint256 amount) external {
        _mint(to, amount);
    }
}

/// @notice Local Anvil devnet bootstrap: deploys mock USDT/USDC + VaultRegistry + ReceiverDeployer.
/// Usage:
///   anvil &
///   forge script script/Devnet.s.sol:DevnetScript --rpc-url http://127.0.0.1:8545 --broadcast --private-key 0xac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80
contract DevnetScript is Script {
    function run() external {
        address owner = vm.envOr("PAYHEX_SAFE_OWNER", address(0xf39Fd6e51aad88F6F4ce6aB8827279cffFb92266));
        address payable vault = payable(vm.envOr("PAYHEX_INITIAL_VAULT", address(0x70997970C51812dc3A010C7d01b50e0d17dc79C8)));

        vm.startBroadcast();
        DevStablecoin usdt = new DevStablecoin("Dev Tether USD", "USDT", 18);
        DevStablecoin usdc = new DevStablecoin("Dev USD Coin", "USDC", 6);

        VaultRegistry registry = new VaultRegistry(owner, vault);
        ReceiverDeployer deployer = new ReceiverDeployer(registry);
        registry.setToken(address(usdt), true);
        registry.setToken(address(usdc), true);
        vm.stopBroadcast();

        console2.log("=== PayHex Local Anvil Devnet ===");
        console2.log("chainId:               ", block.chainid);
        console2.log("safeOwner:             ", owner);
        console2.log("defaultVault:          ", vault);
        console2.log("vaultRegistry:         ", address(registry));
        console2.log("receiverDeployer:      ", address(deployer));
        console2.log("receiverImplementation:", deployer.implementation());
        console2.log("devUSDT (18 dec):      ", address(usdt));
        console2.log("devUSDC (6 dec):       ", address(usdc));
    }
}
