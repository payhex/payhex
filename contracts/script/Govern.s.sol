// SPDX-License-Identifier: MIT
pragma solidity ^0.8.28;

import {Script, console2} from "forge-std/Script.sol";
import {VaultRegistry} from "../src/PayHex.sol";

/// @notice Safe governance helpers: direct broadcast or Safe Transaction Builder calldata logging.
contract GovernScript is Script {
    function setToken(address registry, address token, bool allowed, bool broadcast) external {
        bytes memory data = abi.encodeCall(VaultRegistry.setToken, (token, allowed));
        if (!broadcast) {
            console2.log("to:", registry);
            console2.logBytes(data);
            return;
        }
        vm.startBroadcast();
        VaultRegistry(registry).setToken(token, allowed);
        vm.stopBroadcast();
    }

    function setAppVault(address registry, string calldata appId, address payable vault, bool broadcast) external {
        bytes32 appHash = keccak256(bytes(appId));
        bytes memory data = abi.encodeCall(VaultRegistry.setAppVault, (appHash, vault));
        if (!broadcast) {
            console2.log("appHash:");
            console2.logBytes32(appHash);
            console2.log("to:", registry);
            console2.logBytes(data);
            return;
        }
        vm.startBroadcast();
        VaultRegistry(registry).setAppVault(appHash, vault);
        vm.stopBroadcast();
    }

    function setDefaultVault(address registry, address payable vault, bool broadcast) external {
        bytes memory data = abi.encodeCall(VaultRegistry.setDefaultVault, (vault));
        if (!broadcast) {
            console2.log("to:", registry);
            console2.logBytes(data);
            return;
        }
        vm.startBroadcast();
        VaultRegistry(registry).setDefaultVault(vault);
        vm.stopBroadcast();
    }

    function setPaused(address registry, bool paused, bool broadcast) external {
        bytes memory data = abi.encodeCall(VaultRegistry.setPaused, (paused));
        if (!broadcast) {
            console2.log("to:", registry);
            console2.logBytes(data);
            return;
        }
        vm.startBroadcast();
        VaultRegistry(registry).setPaused(paused);
        vm.stopBroadcast();
    }

    function setExecutor(address registry, address executor, bool allowed, bool broadcast) external {
        bytes memory data = abi.encodeCall(VaultRegistry.setExecutor, (executor, allowed));
        if (!broadcast) {
            console2.log("to:", registry);
            console2.logBytes(data);
            return;
        }
        vm.startBroadcast();
        VaultRegistry(registry).setExecutor(executor, allowed);
        vm.stopBroadcast();
    }
}
