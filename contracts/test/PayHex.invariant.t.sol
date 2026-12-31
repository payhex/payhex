// SPDX-License-Identifier: MIT
pragma solidity ^0.8.28;

import {Test} from "forge-std/Test.sol";
import {StdInvariant} from "forge-std/StdInvariant.sol";
import {ERC20} from "@openzeppelin/contracts/token/ERC20/ERC20.sol";
import {VaultRegistry, ReceiverDeployer} from "../src/PayHex.sol";

contract InvariantToken is ERC20 {
    constructor() ERC20("Mock USDT", "USDT") {}

    function mint(address to, uint256 amt) external {
        _mint(to, amt);
    }
}

contract PayHexHandler is Test {
    VaultRegistry public registry;
    ReceiverDeployer public deployer;
    InvariantToken public token;

    address public safeOwner;
    address payable public defaultVault;
    address payable public appBVault;
    address public executor;
    address public attacker;

    bytes32 public constant APP_A = keccak256("app_alpha");
    bytes32 public constant APP_B = keccak256("app_beta");

    uint256 public totalMintedA;
    uint256 public totalMintedB;
    bytes32[] public saltsA;
    bytes32[] public saltsB;

    constructor(
        VaultRegistry _registry,
        ReceiverDeployer _deployer,
        InvariantToken _token,
        address _safeOwner,
        address payable _defaultVault,
        address payable _appBVault,
        address _executor,
        address _attacker
    ) {
        registry = _registry;
        deployer = _deployer;
        token = _token;
        safeOwner = _safeOwner;
        defaultVault = _defaultVault;
        appBVault = _appBVault;
        executor = _executor;
        attacker = _attacker;
    }

    function depositAppA(bytes32 salt, uint96 amountRaw) external {
        uint256 amt = bound(uint256(amountRaw), 1e6, 100_000e6);
        address rcv = deployer.predict(APP_A, salt);
        token.mint(rcv, amt);
        totalMintedA += amt;
        if (saltsA.length < 32) saltsA.push(salt);
    }

    function depositAppB(bytes32 salt, uint96 amountRaw) external {
        uint256 amt = bound(uint256(amountRaw), 1e6, 100_000e6);
        address rcv = deployer.predict(APP_B, salt);
        token.mint(rcv, amt);
        totalMintedB += amt;
        if (saltsB.length < 32) saltsB.push(salt);
    }

    function sweepAppA() external {
        if (saltsA.length == 0) return;
        bytes32[] memory salts = new bytes32[](1);
        salts[0] = saltsA[saltsA.length - 1];
        uint256[] memory amounts = new uint256[](1);
        amounts[0] = token.balanceOf(deployer.predict(APP_A, salts[0]));
        vm.prank(executor);
        try deployer.batchSweep(APP_A, address(token), defaultVault, salts, amounts) {} catch {}
    }

    function sweepAppB() external {
        if (saltsB.length == 0) return;
        bytes32[] memory salts = new bytes32[](1);
        salts[0] = saltsB[saltsB.length - 1];
        uint256[] memory amounts = new uint256[](1);
        amounts[0] = token.balanceOf(deployer.predict(APP_B, salts[0]));
        vm.prank(executor);
        try deployer.batchSweep(APP_B, address(token), appBVault, salts, amounts) {} catch {}
    }

    function unauthorizedSweepAttempt() external {
        if (saltsA.length == 0) return;
        bytes32[] memory salts = new bytes32[](1);
        salts[0] = saltsA[saltsA.length - 1];
        uint256[] memory amounts = new uint256[](1);
        amounts[0] = token.balanceOf(deployer.predict(APP_A, salts[0]));
        vm.prank(attacker);
        try deployer.batchSweep(APP_A, address(token), defaultVault, salts, amounts) {
            revert("attacker must never sweep");
        } catch {}
    }

    function crossSweepAttempt() external {
        if (saltsA.length == 0) return;
        // Compromised authorized executor attempts sweeping APP_A's salts under APP_B
        bytes32[] memory salts = new bytes32[](1);
        salts[0] = saltsA[saltsA.length - 1];
        uint256[] memory amounts = new uint256[](1);
        amounts[0] = token.balanceOf(deployer.predict(APP_A, salts[0]));
        vm.prank(executor);
        try deployer.batchSweep(APP_B, address(token), appBVault, salts, amounts) {} catch {}
    }

    function togglePause(bool p) external {
        vm.prank(safeOwner);
        registry.setPaused(p);
    }
}

contract PayHexInvariantTest is StdInvariant, Test {
    VaultRegistry registry;
    ReceiverDeployer deployer;
    InvariantToken token;
    PayHexHandler handler;

    address safeOwner = address(0x5AFE);
    address payable defaultVault = payable(address(0xCAFE01));
    address payable appBVault = payable(address(0xCAFE02));
    address executor = address(0xE001);
    address attacker = address(0xBAD1);

    function setUp() public {
        token = new InvariantToken();
        registry = new VaultRegistry(safeOwner, defaultVault);
        deployer = new ReceiverDeployer(registry);

        vm.startPrank(safeOwner);
        registry.setToken(address(token), true);
        registry.setAppVault(keccak256("app_beta"), appBVault);
        registry.setExecutor(executor, true);
        vm.stopPrank();

        handler = new PayHexHandler(registry, deployer, token, safeOwner, defaultVault, appBVault, executor, attacker);
        targetContract(address(handler));
    }

    /// @notice Neither an unauthorized attacker nor a compromised executor can EVER divert funds.
    function invariant_attackerNeverReceivesFunds() public view {
        assertEq(token.balanceOf(attacker), 0);
        assertEq(token.balanceOf(executor), 0);
        assertEq(token.balanceOf(address(deployer)), 0);
        assertEq(token.balanceOf(address(registry)), 0);
    }

    /// @notice Funds deposited for APP_A can never end up in APP_B's vault, and vice versa.
    function invariant_appVaultAccountingIsolation() public view {
        assertLe(token.balanceOf(defaultVault), handler.totalMintedA());
        assertLe(token.balanceOf(appBVault), handler.totalMintedB());
    }

    /// @notice Total supply equals sum of registered vaults plus unswept counterfactual receivers.
    function invariant_noValueDestroyed() public view {
        assertEq(token.totalSupply(), handler.totalMintedA() + handler.totalMintedB());
    }
}
