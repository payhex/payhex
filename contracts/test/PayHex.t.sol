// SPDX-License-Identifier: MIT
pragma solidity ^0.8.28;

import {Test} from "forge-std/Test.sol";
import {VaultRegistry, Receiver, ReceiverDeployer} from "../src/PayHex.sol";

contract MockERC20 {
    mapping(address => uint256) public balanceOf;
    uint8 public immutable decimals;

    constructor(uint8 dec) {
        decimals = dec;
    }

    function mint(address to, uint256 amount) external {
        balanceOf[to] += amount;
    }

    function transfer(address to, uint256 amount) external returns (bool) {
        require(balanceOf[msg.sender] >= amount, "INSUFFICIENT");
        balanceOf[msg.sender] -= amount;
        balanceOf[to] += amount;
        return true;
    }
}

/// @notice Mimics Ethereum/BSC legacy USDT without boolean return value.
contract MockNonStandardUSDT {
    mapping(address => uint256) public balanceOf;

    function mint(address to, uint256 amount) external {
        balanceOf[to] += amount;
    }

    function transfer(address to, uint256 amount) external {
        require(balanceOf[msg.sender] >= amount, "INSUFFICIENT");
        balanceOf[msg.sender] -= amount;
        balanceOf[to] += amount;
    }
}

/// @notice Fee-on-transfer token must be rejected by Receiver.sweep exact balance assertion.
contract MockFeeToken {
    mapping(address => uint256) public balanceOf;

    function mint(address to, uint256 amount) external {
        balanceOf[to] += amount;
    }

    function transfer(address to, uint256 amount) external returns (bool) {
        require(balanceOf[msg.sender] >= amount, "INSUFFICIENT");
        balanceOf[msg.sender] -= amount;
        balanceOf[to] += (amount * 99) / 100;
        return true;
    }
}

contract PayHexTest is Test {
    address internal safeOwner = address(0x5AFE);
    address payable internal defaultVault = payable(address(0xD001));
    address payable internal alphaVault = payable(address(0xF001));
    address payable internal betaVault = payable(address(0xC001));
    address internal executor = address(0xE001);

    VaultRegistry internal registry;
    ReceiverDeployer internal deployer;
    MockERC20 internal usdc;
    MockNonStandardUSDT internal legacyUsdt;
    MockFeeToken internal feeToken;

    bytes32 internal constant APP_ALPHA = keccak256("app_alpha");
    bytes32 internal constant APP_BETA = keccak256("app_beta");

    function setUp() public {
        registry = new VaultRegistry(safeOwner, defaultVault);
        deployer = new ReceiverDeployer(registry);
        usdc = new MockERC20(6);
        legacyUsdt = new MockNonStandardUSDT();
        feeToken = new MockFeeToken();

        vm.startPrank(safeOwner);
        registry.setToken(address(usdc), true);
        registry.setToken(address(legacyUsdt), true);
        registry.setToken(address(feeToken), true);
        registry.setExecutor(executor, true);
        vm.stopPrank();
    }

    function _amount(uint256 value) private pure returns (uint256[] memory amounts) {
        amounts = new uint256[](1);
        amounts[0] = value;
    }

    function testPlanInvalidatedByDepositOrVaultChange() public {
        bytes32[] memory salts = new bytes32[](2);
        salts[1] = bytes32(uint256(1));
        uint256[] memory amounts = new uint256[](2);
        amounts[0] = amounts[1] = 10;
        address first = deployer.predict(APP_ALPHA, salts[0]);
        usdc.mint(first, 10);
        usdc.mint(deployer.predict(APP_ALPHA, salts[1]), 11);
        vm.startPrank(safeOwner);
        vm.expectRevert(ReceiverDeployer.BalanceChanged.selector);
        deployer.batchSweep(APP_ALPHA, address(usdc), defaultVault, salts, amounts);
        assertEq(usdc.balanceOf(first), 10);
        assertEq(usdc.balanceOf(defaultVault), 0);
        amounts[1] = 11;
        registry.setAppVault(APP_ALPHA, alphaVault);
        vm.expectRevert(ReceiverDeployer.VaultChanged.selector);
        deployer.batchSweep(APP_ALPHA, address(usdc), defaultVault, salts, amounts);
        vm.stopPrank();
    }

    function testBatchLimits() public {
        bytes32[] memory salts = new bytes32[](32);
        uint256[] memory amounts = new uint256[](32);
        for (uint256 i; i < 32; ++i) {
            salts[i] = bytes32(i);
            amounts[i] = 1;
            usdc.mint(deployer.predict(APP_ALPHA, salts[i]), 1);
        }
        vm.startPrank(executor);
        vm.expectRevert(ReceiverDeployer.InvalidBatch.selector);
        deployer.batchSweep(APP_ALPHA, address(usdc), defaultVault, new bytes32[](33), new uint256[](33));
        vm.expectRevert(ReceiverDeployer.InvalidBatch.selector);
        deployer.batchSweep(APP_ALPHA, address(usdc), defaultVault, salts, _amount(1));
        deployer.batchSweep(APP_ALPHA, address(usdc), defaultVault, salts, amounts);
        assertEq(usdc.balanceOf(defaultVault), 32);
        vm.stopPrank();
    }

    function testUnauthorizedCallerCannotFrontRunSweep() public {
        bytes32 salt = keccak256("tainted-user");
        address rcv = deployer.predict(APP_ALPHA, salt);
        usdc.mint(rcv, 50_000_000);

        bytes32[] memory salts = new bytes32[](1);
        salts[0] = salt;

        // Random attacker cannot force tainted funds into cold vault even with known (appHash, userSalt)
        address attacker = address(0xBAD1);
        vm.prank(attacker);
        vm.expectRevert(ReceiverDeployer.UnauthorizedExecutor.selector);
        deployer.batchSweep(APP_ALPHA, address(usdc), defaultVault, salts, _amount(50_000_000));

        // Revoked executor is blocked immediately
        vm.prank(safeOwner);
        registry.setExecutor(executor, false);
        vm.prank(executor);
        vm.expectRevert(ReceiverDeployer.UnauthorizedExecutor.selector);
        deployer.batchSweep(APP_ALPHA, address(usdc), defaultVault, salts, _amount(50_000_000));

        // Safe owner can still sweep directly in zero-hot-key mode without setExecutor
        vm.prank(safeOwner);
        deployer.batchSweep(APP_ALPHA, address(usdc), defaultVault, salts, _amount(50_000_000));
        assertEq(usdc.balanceOf(defaultVault), 50_000_000);
    }

    function testDefaultVaultFallbackAndAppOverride() public {
        bytes32 s1 = keccak256("user-1");
        bytes32 s2 = keccak256("user-2");
        address r1 = deployer.predict(APP_ALPHA, s1);
        address r2 = deployer.predict(APP_BETA, s2);

        assertEq(r1.code.length, 0);
        usdc.mint(r1, 50_000_000);
        usdc.mint(r2, 80_000_000);

        // Before app override, APP_ALPHA routes to defaultVault.
        bytes32[] memory batch1 = new bytes32[](1);
        batch1[0] = s1;
        vm.prank(executor);
        deployer.batchSweep(APP_ALPHA, address(usdc), defaultVault, batch1, _amount(50_000_000));
        assertEq(usdc.balanceOf(defaultVault), 50_000_000);
        assertGt(r1.code.length, 0);

        // Safe sets dedicated vaults per app; subsequent sweeps route independently.
        vm.startPrank(safeOwner);
        registry.setAppVault(APP_ALPHA, alphaVault);
        registry.setAppVault(APP_BETA, betaVault);
        vm.stopPrank();

        usdc.mint(r1, 25_000_000);
        vm.prank(executor);
        deployer.batchSweep(APP_ALPHA, address(usdc), alphaVault, batch1, _amount(25_000_000));
        assertEq(usdc.balanceOf(alphaVault), 25_000_000);

        bytes32[] memory batch2 = new bytes32[](1);
        batch2[0] = s2;
        vm.prank(executor);
        deployer.batchSweep(APP_BETA, address(usdc), betaVault, batch2, _amount(80_000_000));
        assertEq(usdc.balanceOf(betaVault), 80_000_000);
    }

    function testExecutorCannotCrossRouteBetweenApps() public {
        vm.startPrank(safeOwner);
        registry.setAppVault(APP_ALPHA, alphaVault);
        registry.setAppVault(APP_BETA, betaVault);
        vm.stopPrank();

        bytes32 salt = keccak256("alpha-user-99");
        address alphaReceiver = deployer.predict(APP_ALPHA, salt);
        usdc.mint(alphaReceiver, 100_000_000);

        // Compromised executor attempts to sweep alphaReceiver under APP_BETA.
        bytes32[] memory salts = new bytes32[](1);
        salts[0] = salt;
        vm.prank(executor);
        vm.expectRevert(ReceiverDeployer.BalanceChanged.selector);
        deployer.batchSweep(APP_BETA, address(usdc), betaVault, salts, _amount(100_000_000));

        // Funds remain untouched on alphaReceiver; betaVault gets zero.
        assertEq(usdc.balanceOf(betaVault), 0);
        assertEq(usdc.balanceOf(alphaReceiver), 100_000_000);
    }

    function testNonStandardUSDTSweepAndFeeTokenRejection() public {
        bytes32 salt = keccak256("legacy-usdt");
        address rcv = deployer.predict(APP_ALPHA, salt);
        legacyUsdt.mint(rcv, 100e18);
        feeToken.mint(rcv, 100e6);

        bytes32[] memory salts = new bytes32[](1);
        salts[0] = salt;

        vm.prank(executor);
        deployer.batchSweep(APP_ALPHA, address(legacyUsdt), defaultVault, salts, _amount(100e18));
        assertEq(legacyUsdt.balanceOf(defaultVault), 100e18);

        vm.prank(executor);
        vm.expectRevert(Receiver.InexactTransfer.selector);
        deployer.batchSweep(APP_ALPHA, address(feeToken), defaultVault, salts, _amount(100e6));
    }

    function testPauseBlocksSweepAndRenounceReverts() public {
        vm.prank(safeOwner);
        vm.expectRevert(VaultRegistry.RenunciationDisabled.selector);
        registry.renounceOwnership();

        bytes32 salt = keccak256("paused");
        address rcv = deployer.predict(APP_ALPHA, salt);
        usdc.mint(rcv, 10_000_000);

        vm.prank(safeOwner);
        registry.setPaused(true);

        bytes32[] memory salts = new bytes32[](1);
        salts[0] = salt;
        vm.prank(executor);
        vm.expectRevert();
        deployer.batchSweep(APP_ALPHA, address(usdc), defaultVault, salts, _amount(10_000_000));
    }

    function testFuzzDistinctAppHashNeverCollides(bytes32 a, bytes32 b, bytes32 salt) public view {
        vm.assume(a != b && a != bytes32(0) && b != bytes32(0));
        assertTrue(deployer.predict(a, salt) != deployer.predict(b, salt));
    }
}
