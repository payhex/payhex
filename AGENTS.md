# AGENTS.md — PayHex v1.0 工程宪章（终态基线）

本文件是开源自托管 EVM 稳定币收款网关 **PayHex**（`github.com/payhex/payhex`）的最高工程红线，适用于所有贡献者与 AI 编码会话。架构决策与边界见 [`docs/DECISIONS.md`](docs/DECISIONS.md)，集成指南见 [`docs/INTEGRATION.md`](docs/INTEGRATION.md)。

---

## 1. 产品定位与 1.0 唯一终态基线

- **单一纯粹定位**：PayHex 是面向全球开发者、SaaS 平台与独立商户的 **轻量单二进制（Go 1.27 + 零 CGO SQLite WAL + 内嵌 React 19 UI）、KYT 合规优先、非托管 EVM 稳定币收款网关**。
- **核心能力（1.0 即 5.0 终态，零历史兼容包袱）**：
  1. **纯 `CREATE2 + EIP-1167` + `VaultRegistry` 执行者鉴权基线**：所有收款地址经极简不可变工厂跨链确定性派生，将 `appHash` 密码学绑定进盐值（`keccak256(abi.encode(appHash, userSalt))`）；`ReceiverDeployer.batchSweep` 链上强校 `registry.canSweep(msg.sender)`（仅 `owner` 或授权 `executors` 可调用，从根源阻断陌生人抢跑归集黑 U）；内嵌可复现 SHA-256 锁定字节码支持纯 Go 无头 CLI `payhex init-chain --broadcast` 与 Safe 治理 JSON 生成（零 Foundry 依赖、零后台浏览器钱包代码）；未配置 `PAYHEX_EXECUTOR_KEY_FILE` 时服务器 **100% 零私钥**（支持 `payhex sweep-offline --safe-json` 离线单笔批扫最多 32 地址，并支持凭单个 `tx_hash` 解析链上 `Swept` 事件一键核销）；配置小额 Gas-Only 热钱包即开启先落盘后广播自动批量归集与原生币低 Gas 监控；
  2. **三大收款形态 + Headless 白标优先**：`Deposit Account`（长期充值户 `dep_*`，支持 `metadata` 透传）、`Payment Order`（一次性订单 `pay_*`，原生 `(app_id, external_order_id)` 唯一幂等、`metadata` 透传、支持 Headless 无头白标 API 零上游暴露、过期自动关单并派发 `order.expired` 事件、微差容差结单与可选托管收银页 `/pay/{token}` `?embed=1`）、`Payment Link`（零代码收款链接 `/l/{slug}`）；
  3. **代码固化 4 链 × 6 官方原生稳定币**：`BSC (BEP20 USDT · 默认推荐)`、`Arbitrum One (USDT + Native USDC)`、`Base (Native USDC)`、`Polygon PoS (USDT + Native USDC)`；
  4. **金融级风控与可信扫链**：双源独立 RPC Quorum + `eth_getLogs` 自适应缩块 + Reorg 熔断 + 多 RPC 自动故障切换；全量 `>= \$1.00`（含 `below_minimum`）双源 Fail-Closed KYT（Chainalysis OFAC Oracle + GoPlus）+ 支持 `kyt_error` 一键重跑恢复与黑 U 永久隔离地址（`quarantined_at` 永不进入归集池）；离线/自动归集前均强制执行 Fail-Closed 链上余额核验；统一强类型 `WebhookEnvelope[T]` + 24 小时双密钥零停机 Webhook 轮换；生产 `local_totp` 强制 2FA TOTP（含单码防重放保护）+ 同源 CSRF + 防反代伪造；原生 Webhook / Telegram 分级告警；
  5. **零热私钥只读风控工具接口**：`POST /v1/kyt/check` 与 `POST /v1/tx/verify`（双源 RPC Quorum 校验）。
- **绝对禁区（Non-Goals）**：
  - 绝不引入 `xpub` 双引擎多态分支、绝不做自动 RBF 重发或不确定态自动重试动钱、绝不托管用户资金或存任意转出热私钥、绝不在后台编辑合约地址/确认数/自定义 ERC-20 或接入浏览器钱包写操作、绝不引入重量级任务调度框架（仅用标准库 `time.NewTicker` 纯 UTC 同步双循环）、绝不手写多语言 SDK（交付 OpenAPI 3.1 + `standardwebhooks` 文档示例）。
- **视觉与术语红线**：
  - 管理后台（`:8090` / `unix://`）采用 Apple × Stripe × Mercury 金融级清爽浅色设计（`#F7F8FA` 侧边栏 + `#FFFFFF` 主画布 + `1px #E6E8EC` 发丝边框 + `#111318` 墨黑主按钮 + `#155EEF` 钴蓝聚焦点缀），**3 组 10 域正交导航**（总览 / 入账流水 / 收款订单 / 充值账户 / 收款链接 / 合规审核 / 资金归集 / 应用与密钥 / Webhooks / 系统设置）+ `⌘K` 全局检索 + `EN / 中文` 切换 + 按条件过滤的防公式注入 CSV 导出；
  - 公开收银台（`:8080`）与 C 端可见文案严禁暴露 `SQLite`、`WAL`、`CREATE2`、`EIP-1167`、`Fail-Closed`、`Quorum`、`KYT`、`GoPlus`、`Chainalysis`、`Huma`、`modernc` 等内部实现词（由 `arch_test.go` 静态强检）。

---

## 2. 严格 5 层单向依赖 DAG 与架构不变量（由 `backend/internal/arch_test.go` 强制）

```text
cmd/payhex ──▶ httpapi   ──▶ gateway · kit
           ──▶ worker    ──▶ gateway · store · kit
           ──▶ adapter/* ──▶ adapter/httpx · gateway · kit
           ──▶ gateway   ──▶ store · kit
           ──▶ store     ──▶ kit · migrations
           ──▶ kit       ──▶ (零内部依赖)
```

1. 除 `cmd/payhex` 外严禁 import `internal/adapter/*`（`adapter/*` 内部仅可共享 `adapter/httpx`，`adapter/kyt` 仅通过接口复用 `adapter/evm`）；
2. `httpapi` 严禁直接 import `internal/store`，且所有 Huma 响应体必须为强类型 DTO（静态禁止 `Body any` / `Data any`）；
3. `gateway` 严禁 import `httpapi`、`worker`、`adapter/*`；
4. **`gateway` 零并发与零直连网络**：静态禁止 `go`、`chan`、`select`、`time.After`、`sync.Mutex`/`RWMutex`、`golang.org/x/sync`、`net/http`，全后端禁 `float32`/`float64`；
5. **不可变根信任不入 SQLite**：`00001_init.sql` 静态禁止出现 `rpc_url`、`goplus_`、`executor_key`、`safe_owner`、`deployer_address` 等基础设施根信任列；协议常量（确认数、官方代币合约、分块上限、原生币归集费用上限）固化于 `adapter/evm/registry.go`；
6. **物理双端口与前端隔离**：`:8080` 物理零 `/admin` 路由；`web/apps/checkout` 严禁引用 `@payhex/admin`、`@payhex/shared/admin` 或 `/admin/v1`；全前端禁 `@radix-ui/*`；
7. **依赖红线**：`github.com/ethereum/go-ethereum` 严格隔离于 `internal/adapter/evm`（坚持纯 Go `CGO_ENABLED=0` 静态构建）；严禁引入 `gorm.io/*`、`labstack/echo*`、`gin-gonic/*`、`go-resty/*`、`github.com/go-co-op/gocron/*`、`github.com/mattn/go-sqlite3`（坚持零 CGO `modernc.org/sqlite`）。

---

## 3. 变更验收门禁

```bash
# 1. Go 静态检查、全量竞态单测、架构守卫与零 CGO 单二进制构建
go vet -C backend ./... && go test -C backend -count=1 -race ./...
CGO_ENABLED=0 go build -C backend -o /tmp/payhex-check ./cmd/payhex && rm -f /tmp/payhex-check

# 2. OpenAPI 契约与前端 Workspace 类型检查、构建
pnpm gen:api-types && pnpm typecheck && pnpm build

# 3. 合约测试（Foundry / Docker amd64）
(cd contracts && forge test -vvv)
```
