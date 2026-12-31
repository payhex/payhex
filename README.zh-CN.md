# PayHex

[English](README.md) | **简体中文**

**单二进制、零 CGO、KYT 合规优先的自托管非托管 EVM 稳定币收款网关。**

PayHex 面向 SaaS 平台、开发者 API 与独立商户，原生支持在 **BNB Smart Chain (BEP20)**、**Arbitrum One**、**Base** 与 **Polygon PoS** 上收取官方原生 **USDT / USDC** —— **零资金托管**、**默认服务器零热私钥**、**按应用密码学冷钱包隔离**、**链上归集执行者鉴权**、**双源 Fail-Closed KYT 黑 U 永久隔离**。

---

## 核心特性

- **单一静态二进制（`Go 1.27` + 零 CGO `SQLite WAL` + 内嵌 React 19 UI）** — 无需 PostgreSQL、Redis、消息队列或日志侧车，严格 5 层单向依赖（`kit` → `store` → `gateway` ← `adapter/*` / `worker` / `httpapi`），单台 1 vCPU VPS 或单容器即可运行；原生内置 Webhook / Telegram 分级告警，可选启用 [Litestream](deploy/litestream.yml) 持续同步 Cloudflare R2。
- **纯 `CREATE2 + EIP-1167` 非托管归集 + 链上执行者鉴权** — 所有收款地址离线跨链确定性派生，将 `appHash = keccak256(app_id)` 密码学绑定进 CREATE2 盐值（`keccak256(abi.encode(appHash, userSalt))`）。`ReceiverDeployer.batchSweep` 链上强校 `VaultRegistry.canSweep(msg.sender)`（阻断陌生人抢跑归集黑 U），且资金强制只能归集至 `VaultRegistry` 中由 Safe 多签设置的默认冷钱包或分应用独立冷钱包。
- **默认 100% 零热私钥 / 可选小额 Gas-Only 自动归集** — 不配置 `PAYHEX_EXECUTOR_KEY_FILE` 时服务器完全不存私钥，可通过 `payhex sweep-offline --safe-json` 或后台一键导出 Safe 批扫包离线归集最多 32 个干净地址，并凭单个 `tx_hash` 自动解析链上 `Swept` 事件一键核销；配置已授权的小额 Gas-Only 热钱包即开启先落盘后广播阈值自动归集与低 Gas 水位预警。
- **三大业务形态（白标无头 API 一等公民）**：
  1. **长期充值户 (`dep_*`)** — 面向积分/余额制 SaaS 与 API 平台，单地址四链通用，支持 `metadata` 透传与黑 U 命中自动隔离换发新地址。
  2. **一次性收款订单 (`pay_*`)** — 原生支持 **Headless 无头白标 API**（在自有域名和界面内直接渲染地址与二维码，零上游暴露）、`metadata` 透传、过期自动关单并触发 `order.expired` Webhook，同时按需开启内嵌托管收银页 `/pay/{token}`（支持 `?embed=1` 纯原生 iframe 嵌入）。
  3. **无代码收款链接 (`lnk_*`)** — 后台一键生成 `/l/{slug}` 固定金额或买家自填金额收款页。
- **金融级风控与只读合规工具**：
  - **代码固化 4 链 × 6 官方原生稳定币**（BSC BEP20 USDT 默认推荐、Arbitrum USDT/USDC、Base USDC、Polygon USDT/USDC），合约地址与确认数写死在代码中，杜绝后台误改风险；
  - **每条部署链需两家独立 RPC**。已确认日志或区块哈希冲突即停扫，人工核查后恢复。最近五分钟内扫链成功才开放新收款。
  - **双源筛查与永久隔离**。所有受支持的正额入账均经过 Chainalysis 和 GoPlus 筛查，包括不足 1 美元的款项。筛查异常需重查，命中风险的地址永久排除在归集计划之外。
  - **统一强类型 Standard Webhooks + 24 小时双签零停机轮换** — 统一 `{"type","timestamp","data"}` 信封，轮换密钥后 24 小时内同时签发新旧双签名；
  - **零私钥只读工具**：`POST /v1/kyt/check`（出金前地址风控）与 `POST /v1/tx/verify`（离线打款回执强验）。
- **物理双端口隔离** — `:8080` 仅承载公开 `/v1/*` API 与可选收银台（物理零 `/admin` 路由）；`:8090`（亦支持 `unix://` 套接字）为 Apple × Stripe 3 组 10 域正交管理后台，默认仅监听 `127.0.0.1`（生产通过 Cloudflare Tunnel + Access 或 SSH 隧道访问）。

---

## 支持网络与原生稳定币

| 网络 | Chain ID | 推荐 | 代码固化原生币种 | 最小确认数 |
| --- | ---: | :---: | --- | ---: |
| **BNB Smart Chain (BEP20)** | `56` | 默认推荐 | `USDT` | `15` |
| **Arbitrum One** | `42161` | | `USDT`, `USDC` | `120` |
| **Base** | `8453` | | `USDC` | `15` |
| **Polygon PoS** | `137` | | `USDT`, `USDC` | `64` |

---

## 60 秒本地零成本体验（Dev 模式）

无需任何 RPC 密钥或真实资产，直接体验完整建单、模拟干净入账与黑 U 拦截隔离：

```bash
# 1. 安装前端依赖、生成 OpenAPI 强类型并构建内嵌 UI + 零 CGO 单二进制
pnpm install && pnpm gen:api-types && pnpm build
CGO_ENABLED=0 go build -C backend -o ../payhex ./cmd/payhex

# 2. 启动本地沙盒模式
./payhex dev
```

演示模式使用内存数据库和模拟支付，默认只监听本机。重启即清空演示数据，请勿向演示地址转入真实资产。

启动后访问：
- **运营管理后台 (`:8090`)**：`http://127.0.0.1:8090`（默认账号 `admin@payhex.local` / `payhex-dev`）
- **OpenAPI 3.1 交互文档 (`:8080`)**：`http://127.0.0.1:8080/v1/docs`
- **演示无代码收款链接 (`:8080`)**：`http://127.0.0.1:8080/l/pro-plan`
- **模拟链上入账（仅 Dev 模式可用）**：
  ```bash
  curl -X POST http://127.0.0.1:8080/public/v1/dev/simulate-payment \
    -H 'Content-Type: application/json' \
    -d '{"to_address":"<收款地址>","chain":"bsc","token":"USDT","amount_usd":"20.00"}'
  ```
  传入 `"flagged": true` 可实时演示黑 U 命中、人工复核拦截与地址自动隔离轮换。

---

## 生产部署（Docker 单容器 + 可选侧车）

> **部署前请核对存量地址。** 本版本采用全新的 1.0 数据库结构，归集 ABI、确定性部署地址和收款地址均有变化。请保留已有数据库、部署清单和已签发地址记录，核对各链余额与在途交易。预览时指定独立的 `--out` 和 Safe 目录。详见[发布检查清单](docs/OPTIMIZATION.md)。

1. **零 Foundry 依赖一键跨链部署不可变 `CREATE2` 合约**（内嵌经 SHA-256 校验锁定的 `PayHex.sol` 字节码）：
   ```bash
   # 先离线推导出跨链完全一致的合约地址，生成 deployments.json 与 Safe 治理批次 JSON：
   payhex init-chain \
     --owner 0xYourSafeMultisig \
     --vault 0xYourColdVault \
     --executor 0xOptionalGasOnlyExecutor \
     --safe-dir ./safe-batches \
     --out ./deployments.json

   # 配好 PAYHEX_RPC_<CHAIN> 后直接纯 Go 跨链广播（无需安装 Foundry）：
   payhex init-chain \
     --owner 0xYourSafeMultisig \
     --vault 0xYourColdVault \
     --executor 0xOptionalGasOnlyExecutor \
     --deployer-key-file ./tmp-gas.key \
     --safe-dir ./safe-batches \
     --out ./deployments.json \
     --broadcast
   ```
   若 Owner 为 Safe 多签，将生成的 `safe-governance-<chain>.json` 拖入 Safe Transaction Builder 即可一次原子启用原生 USDT/USDC 白名单并（可选）授权 Gas-Only 归集执行者。上线后可在后台 **「系统设置 → 链上合约根信任巡检」** 实时只读核验 Owner、白名单与 Executor 授权状态，并随时导出 Safe 治理 JSON。
2. **准备不可变 `.env` 根配置**：
   ```bash
   cp .env.example .env
   openssl rand -hex 32                                                       # 生成 PAYHEX_ENCRYPTION_KEY
   payhex init-admin --email admin@example.com --password 'your-strong-pass'  # 一步生成密码哈希与强制 2FA TOTP 密钥
   ```
3. **启动前强校验并拉起服务**：
   ```bash
   payhex check-config
   docker compose up -d
   ```
   按需开启增强能力（无需改动主镜像）：
   - 持续备份 SQLite WAL 至 Cloudflare R2：`PAYHEX_LITESTREAM=true docker compose --profile r2 up -d`
   - 原生分级告警推送（P0/P1 紧急通道 vs P2 普通通道）：在 `.env` 配置 `PAYHEX_ALERT_WEBHOOK_URL` 或 `PAYHEX_TELEGRAM_BOT_TOKEN` 即可。

### 多主体与多应用拓扑原则

- **同一主体下多个产品/业务线 → 在同一实例内建多个 App**：共用一套合约、Safe 与管理后台，内部隔离 API 密钥、Webhook、订单命名空间与可选分金库（`VaultRegistry.setAppVault`）。
- **对外不可关联的独立业务 → 按主体拆分为独立实例**：独立服务器、数据库、Safe（底层签名地址零重合）、独立 `payhex init-chain` 合约套件、由主流交易所分别直充 Gas，并隔离金库出金地址。
- **域名与反代收敛**：优先纯内网 Headless 接入（`:8080` 不暴露公网，Webhook 直接推往业务自有公网 HTTPS 入口）；若需开放托管收银页，须挂在**各自独立主域名**的支付子域名下（如 `pay.brand-a.com` 与 `pay.brand-b.com`，切勿共用同一根域名的不同子域名），反代层仅放行 `/pay/*`、`/l/*`、`/assets/*`、`/public/v1/*` 并将 `/v1/*` 拦截为 `404`，`:8090` 管理后台永不暴露公网。详见[架构决策 (ADR-010)](docs/DECISIONS.md) 与[安全边界说明](SECURITY.md#multi-app--on-chain-linkability-boundary)。

---

## 运营与恢复

- 在合规审核页逐笔勾选迟到款。接受履约须达到订单容差，并发出一次 `order.paid`。仅回收至金库保留关闭状态，须人工归集，商户另行处理退款。
- 停用网络后停止新收款和自动归集，继续监测历史地址。网络健康且未冻结时可手动导出。归集结果不确定时保留预占，凭双源确认的链上证据核销。
- **已有实例升级收银台品牌配置**。对于由当前 `00001_init.sql` 初始化的数据库，停服并完成一致性备份，先对恢复副本运行 `payhex migrate-db --data-dir <恢复目录>`。验库通过后，在停服状态下对原数据目录执行同一命令。新建实例自动初始化。升级保留原有品牌名称，默认主题色为石墨黑。重新开放收款前请到「应用与密钥」核对对外显示的品牌，尤其是旧版本自动填入的内部应用名。
- 在独立恢复目录运行 `payhex verify-db --data-dir <恢复目录>`，核对应用、收款地址、流水与待确认批次数。验库不会创建或升级数据库。仅在可信代理覆盖来源头且源站禁止直连时启用 `PAYHEX_TRUST_CF_HEADERS`。

## 文档导航

- [**开发集成指南**](docs/INTEGRATION.md) — Headless 充值户、白标订单、托管收银台（`?embed=1`）、Go/TS/Python/PHP Standard Webhooks 验签（含 24h 双签轮换）与只读风控工具。
- [**架构决策记录 (ADR)**](docs/DECISIONS.md) — 5 层单向依赖、`CREATE2` 盐绑定、`VaultRegistry.canSweep`、SQLite WAL 不变量与明确不做边界。
- [**OpenAPI 3.1 规范**](docs/openapi.json) — 由 Go Huma v2 直接生成的机器可读契约。
- [**安全策略与免责声明**](SECURITY.md) — 威胁模型、根信任隔离与非托管开源声明。

---

## 开源协议

- 后端、前端与工具代码：**Apache-2.0**（[`LICENSE`](LICENSE)、[`NOTICE`](NOTICE)）
- `contracts/` 下智能合约：**MIT**（[`contracts/LICENSE-MIT`](contracts/LICENSE-MIT)）
