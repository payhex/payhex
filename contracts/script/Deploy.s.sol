// SPDX-License-Identifier: MIT
pragma solidity ^0.8.28;

import {Script, console2} from "forge-std/Script.sol";
import {VaultRegistry, ReceiverDeployer} from "../src/PayHex.sol";

/// @notice Deterministic cross-chain CREATE2 deployment via Nick's factory (inherited CREATE2_FACTORY = 0x4e59b448...).
contract DeployScript is Script {
    bytes32 internal constant DEPLOY_SALT = bytes32(0);

    function plan(address safeOwner, address payable initialVault)
        public
        pure
        returns (address registryAddr, address deployerAddr)
    {
        bytes memory regInit = abi.encodePacked(type(VaultRegistry).creationCode, abi.encode(safeOwner, initialVault));
        registryAddr = vm.computeCreate2Address(DEPLOY_SALT, keccak256(regInit), CREATE2_FACTORY);

        bytes memory depInit = abi.encodePacked(type(ReceiverDeployer).creationCode, abi.encode(registryAddr));
        deployerAddr = vm.computeCreate2Address(DEPLOY_SALT, keccak256(depInit), CREATE2_FACTORY);
    }

    function run() external {
        address safeOwner = vm.envAddress("PAYHEX_SAFE_OWNER");
        address payable initialVault = payable(vm.envAddress("PAYHEX_INITIAL_VAULT"));

        require(CREATE2_FACTORY.code.length > 0, "Missing Nick CREATE2 factory");
        (address expectedReg, address expectedDep) = plan(safeOwner, initialVault);

        bytes memory regInit = abi.encodePacked(type(VaultRegistry).creationCode, abi.encode(safeOwner, initialVault));
        bytes memory depInit = abi.encodePacked(type(ReceiverDeployer).creationCode, abi.encode(expectedReg));

        vm.startBroadcast();
        if (expectedReg.code.length == 0) {
            (bool ok, bytes memory ret) = CREATE2_FACTORY.call(abi.encodePacked(DEPLOY_SALT, regInit));
            require(ok && ret.length == 20, "Deploy VaultRegistry failed");
            require(address(bytes20(ret)) == expectedReg, "VaultRegistry address mismatch");
        }
        if (expectedDep.code.length == 0) {
            (bool ok, bytes memory ret) = CREATE2_FACTORY.call(abi.encodePacked(DEPLOY_SALT, depInit));
            require(ok && ret.length == 20, "Deploy ReceiverDeployer failed");
            require(address(bytes20(ret)) == expectedDep, "ReceiverDeployer address mismatch");
        }
        vm.stopBroadcast();

        address impl = ReceiverDeployer(expectedDep).implementation();
        console2.log("chainId:", block.chainid);
        console2.log("vaultRegistry:", expectedReg);
        console2.log("receiverDeployer:", expectedDep);
        console2.log("receiverImplementation:", impl);
    }
}
