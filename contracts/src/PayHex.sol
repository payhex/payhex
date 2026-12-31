// SPDX-License-Identifier: MIT
pragma solidity ^0.8.28;

import {Clones} from "@openzeppelin/contracts/proxy/Clones.sol";
import {Ownable2Step, Ownable} from "@openzeppelin/contracts/access/Ownable2Step.sol";
import {Pausable} from "@openzeppelin/contracts/utils/Pausable.sol";
import {ReentrancyGuard} from "@openzeppelin/contracts/utils/ReentrancyGuard.sol";
import {Address} from "@openzeppelin/contracts/utils/Address.sol";
import {IERC20, SafeERC20} from "@openzeppelin/contracts/token/ERC20/utils/SafeERC20.sol";

/// @title VaultRegistry
/// @notice Owned by a cross-chain Safe multisig. Governs defaultVault, per-app vault overrides,
///         allowed ERC-20 token whitelist, and emergency sweep pause. Non-upgradeable by design.
contract VaultRegistry is Ownable2Step, Pausable {
    error RenunciationDisabled();
    error InvalidAddress();
    error InvalidAppHash();
    error TokenNotAllowed();
    error VaultNotConfigured();

    address payable public defaultVault;
    mapping(bytes32 => address payable) public appVaults;
    mapping(address => bool) public allowedTokens;
    mapping(address => bool) public executors;

    event DefaultVaultUpdated(address indexed previousVault, address indexed newVault);
    event AppVaultUpdated(bytes32 indexed appHash, address indexed previousVault, address indexed newVault);
    event TokenUpdated(address indexed token, bool allowed);
    event ExecutorUpdated(address indexed executor, bool allowed);

    constructor(address safeOwner, address payable initialVault) Ownable(safeOwner) {
        if (safeOwner == address(0) || initialVault == address(0) || initialVault == address(this)) {
            revert InvalidAddress();
        }
        defaultVault = initialVault;
        emit DefaultVaultUpdated(address(0), initialVault);
    }

    function renounceOwnership() public pure override {
        revert RenunciationDisabled();
    }

    function setDefaultVault(address payable next) external onlyOwner {
        if (next == address(0) || next == address(this) || allowedTokens[next]) {
            revert InvalidAddress();
        }
        address prev = defaultVault;
        defaultVault = next;
        emit DefaultVaultUpdated(prev, next);
    }

    /// @notice Assign an app-specific vault override, or pass address(0) to fall back to defaultVault.
    function setAppVault(bytes32 appHash, address payable next) external onlyOwner {
        if (appHash == bytes32(0)) revert InvalidAppHash();
        if (next == address(this) || (next != address(0) && allowedTokens[next])) {
            revert InvalidAddress();
        }
        address prev = appVaults[appHash];
        appVaults[appHash] = next;
        emit AppVaultUpdated(appHash, prev, next);
    }

    /// @notice Authorize or revoke an ERC-20 token (or address(0) for native coin rescue).
    function setToken(address token, bool allowed) external onlyOwner {
        if (allowed && token != address(0)) {
            if (token.code.length == 0 || token == defaultVault || token == address(this)) {
                revert InvalidAddress();
            }
            IERC20(token).balanceOf(address(this));
        }
        allowedTokens[token] = allowed;
        emit TokenUpdated(token, allowed);
    }

    function setPaused(bool value) external onlyOwner {
        if (value && !paused()) {
            _pause();
        } else if (!value && paused()) {
            _unpause();
        }
    }

    /// @notice Authorize or revoke a gas-only executor allowed to invoke ReceiverDeployer.batchSweep.
    ///         The Safe owner is always implicitly authorized (for zero-hot-key offline sweeps).
    function setExecutor(address executor, bool allowed) external onlyOwner {
        if (allowed && (executor == address(0) || executor == address(this))) {
            revert InvalidAddress();
        }
        executors[executor] = allowed;
        emit ExecutorUpdated(executor, allowed);
    }

    function canSweep(address caller) external view returns (bool) {
        return caller == owner() || executors[caller];
    }

    function resolve(bytes32 appHash, address token) external view whenNotPaused returns (address payable) {
        if (!allowedTokens[token]) revert TokenNotAllowed();
        address payable target = appVaults[appHash];
        if (target == address(0)) {
            target = defaultVault;
        }
        if (target == address(0)) revert VaultNotConfigured();
        return target;
    }
}

/// @title Receiver
/// @notice Immutable EIP-1167 minimal proxy implementation. Resolves destination dynamically
///         from VaultRegistry and asserts exact ERC-20 balance delivery (rejects fee-on-transfer).
contract Receiver {
    error DeployerOnly();
    error InvalidTarget();
    error InexactTransfer();

    VaultRegistry public immutable registry;
    address public immutable deployer;

    constructor(VaultRegistry registry_) {
        registry = registry_;
        deployer = msg.sender;
    }

    receive() external payable {}

    function sweep(bytes32 appHash, address token, uint256 amount) external returns (address payable target) {
        if (msg.sender != deployer) revert DeployerOnly();
        target = registry.resolve(appHash, token);
        if (target == address(this) || target == token) revert InvalidTarget();

        if (token == address(0)) {
            Address.sendValue(target, amount);
        } else {
            IERC20 erc20 = IERC20(token);
            uint256 beforeBal = erc20.balanceOf(target);
            SafeERC20.safeTransfer(erc20, target, amount);
            if (erc20.balanceOf(target) != beforeBal + amount) revert InexactTransfer();
        }
    }
}

/// @title ReceiverDeployer
/// @notice Deterministically deploys EIP-1167 Receiver clones via CREATE2 with appHash-bound salts
///         so an executor can never cross-route one application's deposits to another app's vault.
contract ReceiverDeployer is ReentrancyGuard {
    error UnauthorizedExecutor();
    error TokenNotAllowed();
    error InvalidAppHash();
    error InvalidBatch();
    error BalanceChanged();
    error VaultChanged();

    VaultRegistry public immutable registry;
    address public immutable implementation;

    event Swept(
        bytes32 indexed appHash,
        address indexed receiver,
        address indexed token,
        address vault,
        uint256 amount
    );

    constructor(VaultRegistry registry_) {
        registry = registry_;
        implementation = address(new Receiver(registry_));
    }

    /// @notice Cryptographically binds appHash into the CREATE2 salt.
    function computeSalt(bytes32 appHash, bytes32 userSalt) public pure returns (bytes32) {
        return keccak256(abi.encode(appHash, userSalt));
    }

    /// @notice Counterfactual cross-chain identical receiver address prediction.
    function predict(bytes32 appHash, bytes32 userSalt) public view returns (address) {
        return Clones.predictDeterministicAddress(implementation, computeSalt(appHash, userSalt), address(this));
    }

    /// @notice Lazily deploys missing Receiver clones and sweeps clean balances to VaultRegistry destination.
    ///         Restricted to VaultRegistry owner (Safe) or authorized gas-only executors so third parties
    ///         cannot front-run KYT screening and force tainted funds into the cold vault.
    function batchSweep(
        bytes32 appHash,
        address token,
        address expectedVault,
        bytes32[] calldata userSalts,
        uint256[] calldata expectedAmounts
    ) external nonReentrant {
        if (!registry.canSweep(msg.sender)) revert UnauthorizedExecutor();
        if (appHash == bytes32(0)) revert InvalidAppHash();
        if (!registry.allowedTokens(token)) revert TokenNotAllowed();

        if (userSalts.length == 0 || userSalts.length > 32 || userSalts.length != expectedAmounts.length)
            revert InvalidBatch();
        if (registry.resolve(appHash, token) != expectedVault) revert VaultChanged();

        for (uint256 i; i < userSalts.length; ++i) {
            bytes32 finalSalt = computeSalt(appHash, userSalts[i]);
            address rcv = Clones.predictDeterministicAddress(implementation, finalSalt, address(this));
            uint256 bal = token == address(0) ? rcv.balance : IERC20(token).balanceOf(rcv);
            if (bal == 0 || bal != expectedAmounts[i]) revert BalanceChanged();

            if (rcv.code.length == 0) {
                Clones.cloneDeterministic(implementation, finalSalt);
            }
            address target = Receiver(payable(rcv)).sweep(appHash, token, bal);
            if (target != expectedVault) revert VaultChanged();
            emit Swept(appHash, rcv, token, target, bal);
        }
    }
}
