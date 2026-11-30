# Reality SNI 守卫（Nginx 核心）实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal：** Reality 入站可开启「防偷流量（SNI 守卫）」：握手经本机 qui 自建静态 Nginx（stream `ssl_preread`），只把白名单 SNI 透传给 CDN 握手目标，其余 SNI 回 TLS 拒绝。

**Architecture：** 新增核心 `nginx`，与 GOST 同级：Agent 子进程、参与 MultiRuntime 修订切换和交接。它没有自己的入站，激活条件和配置都从用户核心上启用了 `sni_guard` 的 Reality 入站推导。MultiRuntime 先渲染 nginx 并分配本机私有端口，再把这些入站在用户核心视图里的 `handshake_target` 改写为 `127.0.0.1:<端口>`，所以 Xray 和 sing-box 的渲染器不需要改。面板负责能力门控、校验、核心安装，以及上游延迟展示和告警。

**Tech Stack：** Go（Agent/面板/contracts）、protobuf、SQLite 迁移、Vue 3 + TS、Bash 安装器、C 静态构建（Nginx + OpenSSL，musl）。

**Spec：** `docs/superpowers/specs/2026-11-29-reality-sni-guard-design.md`（Owner 2026-11-29 通过）

## Global Constraints

- 起点：工作区现有未提交改动（含 `migrations/0167_service_set_folders.sql`）提交后，从新的 main 开始；版本暂定 v1.13.0。迁移号取那时 main 上的下一个空闲号，下文记作 `<N>`。
- AGENTS.md：新增测试和运行测试须 Owner 明确同意。本计划列出的测试在开工时一次性征得同意；按 Owner 习惯，全部任务实现完再统一跑本地检查，然后跑一次门禁（`bash scripts/quick-check.sh --release`，完整门禁 `bash scripts/check.sh` 在发布提交上跑）。未经要求不提交、不推送。
- 不写兜底：守卫缺失或不健康时不得静默直连 `handshake_target`；没有 nameserver 时渲染报错；`coreRuntime()` 遇到未知核心名必须报错，不得落到 xray。
- 兼容下限 v1.7.5。旧 Agent 不上报 `nginx_core_supported`：开关仍显示，打开时提示先升级 Agent；保存和发布都拒绝。`sni_guard` 缺省 false，旧修订语义不变。
- 固定值：核心名 `nginx`；JSON 字段 `sni_guard`（入站 Reality）、`sniGuard`（预设）；proto `Hello.nginx_core_supported = 35`、`CoreStatus.guard_targets = 6`；表列 `nodes.nginx_core_supported`；错误码 `sni_guard_core_unsupported`（保存）、`sni_guard_core_missing`（发布）、`sni_guard_conflict`、`sni_guard_shared_domain`、`core_in_use`；共享域名后缀 `cloudfront.net`、`workers.dev`、`pages.dev`；上游探测周期 60 s；运行目录 `runtime/nginx/`；只监听 `127.0.0.1`；`access_log off`；resolver 取 `/etc/resolv.conf`，`valid=60s`；产物名 `nginx-<版本>-qui.<序号>-linux-<amd64|arm64>.tar.gz`。
- 界面文案：开关「防偷流量（SNI 守卫）」；核心显示名「Nginx（Reality 防偷守卫）」；告警标题「Reality 握手目标异常」。
- 不可用就隐藏，不置灰；例外是已开启入站的当前值，以及 Owner 2026-11-29 指定的例外：「防偷流量」开关对所有 Reality 入站始终显示，没装 Nginx 时弹出安装确认（见 Task 9）。
- 行为改动同步 `docs/project-spec.md` 对应章节。

## Review Focus

1. **节点同时有守卫入站和未守卫入站，用的是同一个 server name**：未守卫入站仍直连目标，守卫入站走守卫；冲突检查只针对守卫入站之间。→ Task 2 `TestGuardRoutesIgnoreUnguardedInbounds`。
2. **守卫入站被停用（`enabled=false`）**：不进路由表；路由表为空时 nginx 不启动，但核心保持已安装，移除仍被 `core_in_use` 拦住。→ Task 2 `TestGuardRoutesSkipDisabled`、Task 8 `TestRemoveNginxBlockedByDisabledGuardedInbound`。
3. **Agent 交接或重启后守卫端口变化**：用户核心的 target 必须与 nginx 实际监听一致，端口要从交接材料中收养，不能重新分配。→ Task 6 `TestGuardPortAdoptedFromHandoverMaterial`。
4. **`/etc/resolv.conf` 只有 IPv6 nameserver 或 `127.0.0.53`**：resolver 正确渲染（IPv6 加方括号）；完全没有 nameserver 时报错。→ Task 4 `TestRenderResolverFromResolvConf`。
5. **上游 CDN 故障期间做发布**：发布不因上游探测失败回滚，Supervisor 不因此阻塞其他核心 refresh。→ Task 5 `TestUpstreamFailureKeepsCoreHealthy`。

---

### Task 0：阶段 0 实机验证（t3，手工，产物丢弃）

**Files：**
- Modify: `docs/superpowers/specs/2026-11-29-reality-sni-guard-design.md` §7（写回结论）

- [ ] **Step 1：** 在 t3（`~/.qui-t12/r.sh t3`）上手工准备 Nginx（含 stream、stream_ssl_preread），配置 `127.0.0.1:<端口>` 守卫，白名单为 Owner 提供的 CF 域名和 CloudFront 域名。另起一个临时 Xray Reality 入站，target 指向守卫。不动 qui 管理的核心配置。
- [ ] **Step 2：** 逐项执行设计 §7 的 1–8，记录命令和结果。路由器端用 192.168.5.5 的 OpenClash 测 mihomo 延迟，测试进程用 `start-stop-daemon -c nobody:nogroup` 绕开 OpenClash 透明代理。
- [ ] **Step 3：** 判断退出条件。§7 第 3 项或第 8 项不成立就停止，回报 Owner。第 6 项决定 Task 4 拒绝监听的具体写法。
- [ ] **Step 4：** 清理 t3 上的临时进程和文件，把结论写回设计 §7。

### Task 1：静态 Nginx 构建与发布产物

**Files：**
- Create: `scripts/build-nginx.sh`
- Modify: `scripts/build-release.sh:72-80`、`pkg/contracts/release/core_source.go:15-39,60-144`、`pkg/contracts/release/core_update.go:145-166`、`.github/workflows/`（提供 `NGINX_BINARY`，参照 `GOST_BINARY` 第 176 行）
- Test: `pkg/contracts/release/core_source_test.go`、`core_update_test.go`

**Interfaces：**
- Produces：`release.CoreComponent("nginx")` 合法；qui 资产正则接受 `nginx-<ver>-qui.<n>-linux-(amd64|arm64).tar.gz`；固定版本常量 `release.QuiNginxVersion`（如 `"1.28.0-qui.1"`，以实际选用的稳定版为准）。

- [ ] **Step 1：写测试** `TestQuiNginxAssetAccepted`：`nginx-1.28.0-qui.1-linux-amd64.tar.gz`、`…-arm64…` 通过；`nginx-1.28.0-linux-amd64.tar.gz`（缺 qui 段）、`…-linux-386…` 拒绝。`TestCoreComponentNginx`：`CoreComponent` 接受 `nginx`。
- [ ] **Step 2：实现 `scripts/build-nginx.sh`**：以 `build-singbox.sh` 为模板（固定版本 + 源码 sha256、隔离目录、amd64/arm64 循环、`readelf` 确认无 INTERP/NEEDED、`.provenance.txt`、可复现 tar）。用 musl 静态工具链编译 Nginx 稳定版 + OpenSSL 3.x；configure 至少带 `--with-stream --with-stream_ssl_module --with-stream_ssl_preread_module`，再加 Task 0 第 6 项确定的拒绝监听所需模块，其余 http 模块尽量 `--without-*`。产物内二进制路径为 `nginx`。
- [ ] **Step 3：** `build-release.sh` 调用该脚本，把 `nginx-*-qui.*` 加入 `SHA256SUMS`；release contracts 加资产正则、URL 前缀、`CorePinnedTarget` 和 `CoreComponent`。
- [ ] **Step 4（批量验证时）：** `go test ./pkg/contracts/release/...` 通过；在本地 Linux 测试机运行 `bash scripts/build-nginx.sh`，`readelf -d` 无 NEEDED，`./nginx -V` 显示上述模块。

### Task 2：Contracts——核心名、字段、校验、守卫路由推导

**Files：**
- Modify: `pkg/contracts/desiredstate/support.go:64-71`（`CoreNginx`）、`cores.go:8-60,138-145`、`reality.go:58-64,98-155`、`state.go:450-463`
- Create: `pkg/contracts/desiredstate/sni_guard.go`
- Test: `pkg/contracts/desiredstate/sni_guard_test.go`

**Interfaces：**
- Produces：
  - `const CoreNginx = "nginx"`；`KnownCore` 包含它；`CarriesUsers(CoreNginx) == false`。
  - `RealityServerSettings.SNIGuard bool \`json:"sni_guard,omitempty"\``
  - `type GuardRoute struct { ServerName string; Target string }`
  - `func (s State) GuardRoutes() []GuardRoute`：遍历 `enabled && Settings.Security==SecurityReality && Reality.SNIGuard` 的入站，每个 server name 一条，按 ServerName 排序去重。
  - `func (s State) WithGuardTarget(target string) State`：返回副本，把上述入站的 `Reality.HandshakeTarget` 改为 `target`，不修改输入。
  - `var SharedCDNSuffixes = []string{"cloudfront.net", "workers.dev", "pages.dev"}`
  - 错误：`ErrSNIGuardConflict`（文本 `sni_guard_conflict`）、`ErrSNIGuardSharedDomain`（`sni_guard_shared_domain`）。
- `ForCore(CoreNginx, …)` 返回不含入站的 State（nginx 不拥有入站）；`state.go:453` 的入站核心白名单不加 nginx（入站不能指定 nginx 核心）。

- [ ] **Step 1：写测试**
  - `TestGuardRoutesCollectsEnabledGuardedReality`：两个守卫入站（`a.example.com`→`a.example.com:443`，`b.example.com`→`b.example.com:443`）→ 两条路由，按名排序。
  - `TestGuardRoutesSkipDisabled`：守卫入站 `Enabled=false` → 空。
  - `TestGuardRoutesIgnoreUnguardedInbounds`：未守卫入站与守卫入站同名不同目标 → `Validate()` 通过，路由只含守卫那条。
  - `TestValidateRejectsGuardConflict`：两个守卫入站，同名 `x.example.com`，目标分别为 `x.example.com:443` 和 `y.example.com:443` → `errors.Is(err, ErrSNIGuardConflict)`。
  - `TestValidateRejectsGuardSharedDomain`：`server_names=["d123.cloudfront.net"]` 或 target 主机名为 `foo.workers.dev` → `ErrSNIGuardSharedDomain`；`sni_guard=false` 时同样配置通过。
  - `TestSNIGuardRequiresReality`：`Security="tls"` 却带 Reality 设置并设 `SNIGuard`，现有校验已拒绝，补一条断言锁住。
  - `TestWithGuardTargetDoesNotMutate`：调用后原 State 的 target 不变，副本中守卫入站为 `127.0.0.1:40001`，未守卫入站不变。
  - `TestNginxIsNotUserCore`：`KnownCore("nginx")`、`!CarriesUsers("nginx")`。
- [ ] **Step 2：实现** 上述类型和函数。共享域名判断按 `name == suffix || strings.HasSuffix(name, "."+suffix)`，写在 `RealityServerSettings.validate()`，仅在 `SNIGuard` 时判断；冲突判断写在 `State.Validate()`。
- [ ] **Step 3（批量验证时）：** `go test ./pkg/contracts/desiredstate/...` 通过。

### Task 3：proto 字段

**Files：**
- Modify: `proto/agent.proto`（`Hello`、`CoreStatus`），运行 `scripts/generate-proto.sh` 重新生成 `pkg/contracts/agentpb`

**Interfaces：**
- Produces：
  - `Hello.nginx_core_supported = 35`（bool）
  - `message GuardTargetStatus { string server_name = 1; string target = 2; uint32 latency_ms = 3; string last_error = 4; uint32 consecutive_failures = 5; google.protobuf.Timestamp checked_at = 6; }`
  - `CoreStatus.guard_targets = 6`（repeated GuardTargetStatus）

- [ ] **Step 1：** 修改 proto，运行 `bash scripts/generate-proto.sh`，生成文件无手改。
- [ ] **Step 2：** 面板 `internal/panel/node/multi_core.go:108` `validateCoreStatuses` 增加边界：guard_targets ≤ 64；server_name 和 target 各 ≤ 255；last_error ≤ 256；只允许出现在 name 为 `nginx` 的 CoreStatus 上。测试 `TestValidateCoreStatusesGuardTargets`（超限和非 nginx 携带时拒绝）。

### Task 4：Agent nginx 适配器——渲染、校验、应用、能力

**Files：**
- Create: `internal/agent/core/nginx/{adapter.go,render.go,capabilities.go,lifetime.go,error_log_linux.go,error_log_other.go}`（结构照抄 `internal/agent/core/gost/` 同名文件）
- Test: `internal/agent/core/nginx/render_test.go`、`real_test.go`（`NGINX_BINARY` 未设时 Skip）

**Interfaces：**
- Consumes：`desiredstate.GuardRoute`、`core.Runtime`/`core.BinaryRuntime`（`internal/agent/core/runtime.go:51-80`）
- Produces：
  - `func New(opts Options) *Adapter`；`Options` 字段对齐 gost（可执行路径、运行目录、logger、`Ports *core.PortAllocator`）
  - `func RenderConfig(routes []desiredstate.GuardRoute, port int, runtimeDir string, resolvConf []byte) ([]byte, error)`：纯函数，写成纯函数是为了能单测
  - `func (a *Adapter) GuardPort() int`：当前已分配或已收养的端口，0 表示无
  - `func Supported() bool`：linux 下 amd64、arm64 为 true
  - `SupportsAccountTelemetry() == false`
  - `func (a *Adapter) SetGuard(routes []desiredstate.GuardRoute, port int)`：MultiRuntime 在持锁状态下、调用 `Render` 前注入；`Render(ctx, part)` 忽略 `part` 中的入站，只用注入的路由和端口生成 `RenderedConfig`。回滚重放的是已渲染的 `RenderedConfig`，不依赖注入状态。不往 `desiredstate.State` 加字段，避免改动面板下发合同。

- [ ] **Step 1：写测试**
  - `TestRenderMapsWhitelistOnly`：路由 `a.example.com→a.example.com:443` → 配置含 `listen 127.0.0.1:<port>`、`ssl_preread on`、map 中 `a.example.com` 映射到该目标、`default` 映射到 `unix:<runtime>/reject.sock`。
  - `TestRenderResolverFromResolvConf`：`nameserver 127.0.0.53` → `resolver 127.0.0.53 valid=60s`；`nameserver 2606:4700:4700::1111` → `[2606:4700:4700::1111]`；空文件 → 返回错误。
  - `TestRenderDisablesAccessLog`：含 `access_log off`，pid、临时目录、error_log 都在 runtimeDir 下，含 `daemon off`。
  - `TestRenderRejectListener`：拒绝监听带 `ssl_reject_handshake on`（写法以 Task 0 第 6 项为准）。
  - `TestRealGuardForwardsWhitelistedAndRejectsOthers`（real，需 `NGINX_BINARY`）：本机起 TLS 1.3 测试站，守卫白名单 `ok.test`。以 `ok.test` 做 SNI 握手成功；以 `bad.test` 收到 TLS alert，且不是读完 ClientHello 就无响应断开。
- [ ] **Step 2：实现** 渲染（stream map + 拒绝监听 + resolver + 日志/pid/temp 路径）、`Validate`（`nginx -t -c <file> -p <runtimeDir>`，输出截断同 gost `render.go:185`）、`Apply`（照 `gost/adapter.go:163-205`：校验 → 停旧 → 启新 → 稳定检查 → 失败恢复上一版）、`Detect`（`nginx -V`，缺 `stream_ssl_preread` 时报错）、stderr 落文件。
- [ ] **Step 3（批量验证时）：** `go test ./internal/agent/core/nginx/...`；在 192.168.5.36 上带 `NGINX_BINARY` 跑 real 测试。

### Task 5：Agent nginx 健康与上游探测

**Files：**
- Create: `internal/agent/core/nginx/health.go`、`probe.go`
- Test: `internal/agent/core/nginx/health_test.go`

**Interfaces：**
- Produces：
  - `func (a *Adapter) Health(ctx) (core.HealthStatus, error)`：子进程存活 + 端口由该 pid 监听（参照 `gost/health.go:74`）+ 随机 SNI 收到拒绝；三项都满足才算健康
  - `func (a *Adapter) GuardTargets() []*pb.GuardTargetStatus`：最近一次上游探测快照，填入该核心的 `CoreStatus.guard_targets`
  - 内部 `probeUpstream(ctx, port int, serverName string) (time.Duration, error)`：对守卫端口发 TLS 1.3 ClientHello（SNI=serverName，不校验证书），收到 TLS 1.3 ServerHello 即成功
  - 探测周期 60 s，在 adapter 内部定时，启动后立即跑一次
- 上游失败**不**影响 `Health` 的结果。

- [ ] **Step 1：写测试**
  - `TestUpstreamFailureKeepsCoreHealthy`：上游目标不可达，守卫进程和拒绝探测正常 → `Health` 健康；`GuardTargets()[0].ConsecutiveFailures` ≥ 1，`LastError` 非空。
  - `TestRejectProbeFailureIsUnhealthy`：随机 SNI 被放行（构造一个 map default 指向上游的错误配置）→ `Health` 不健康。
  - `TestUpstreamRecoveryResetsFailures`：失败后恢复 → `ConsecutiveFailures==0`，`LatencyMs>0`。
- [ ] **Step 2：实现** 健康和探测；`MultiRuntime.coreHealthsLocked` 和 `CoreStatuses` 为 nginx 附上 `GuardTargets()`（`internal/agent/core/multi.go:383-428`）。
- [ ] **Step 3（批量验证时）：** `go test ./internal/agent/core/nginx/... ./internal/agent/core/`。

### Task 6：MultiRuntime、核心清单与交接集成

**Files：**
- Modify: `internal/agent/core/multi.go:40-55,169-252`、`multi_handover.go:168-230`、`names.go:9-19`、`internal/agent/control/core_membership.go:24-33`、`control/control.go:312-365,724`、`internal/agent/configuration/config.go:84-104`、`configuration/inventory.go:57-61`、`internal/agent/agentprocess/process.go:262`、`internal/agent/control/replacement_drain.go:92`、`internal/platform/config/config.go:259-260`
- Create: `internal/agent/core/nginx/handover_linux.go`、`handover_other.go`（照 `gost/handover_linux.go`）
- Test: `internal/agent/core/multi_test.go`（新增用例）、`internal/agent/control/core_membership_test.go`

**Interfaces：**
- Consumes：Task 2 的 `GuardRoutes`、`WithGuardTarget`；Task 4 的 `Adapter`、`GuardPort`、`SetGuard`
- Produces：MultiRuntime 行为——
  - `NewMultiRuntime` 后 `m.names` 中 `nginx` 永远排第一，与传入顺序无关
  - render：`routes := s.GuardRoutes()`。非空时，nginx 用 `m.guardPort` 渲染：若为 0，先 `m.ports.Allocate()` 并缓存；交接收养时从 nginx 的 `RuntimeMaterial.PrivatePorts` 赋值。用户核心用 `s.WithGuardTarget("127.0.0.1:"+port).ForCore(name, primary)`。路由为空时 nginx 不激活；存在守卫路由但 nginx 未安装时，render 返回错误 `sni_guard_core_missing`，不降级直连。
  - 第二遍渲染同样用改写后的 State
  - 核心上限 3 → 4；`CoreNames()` 含 `nginx`；`coreRuntime("nginx")` 返回 nginx 适配器，未知名报错
  - `Hello.NginxCoreSupported = nginx.Supported()`

- [ ] **Step 1：写测试**
  - `TestNginxOrderedFirst`：以 xray、nginx 顺序传入 → `Names()[0]=="nginx"`。
  - `TestGuardRewritesUserCoreTarget`：State 含守卫入站 → `r.Cores["xray"]` 的渲染输入中 target 为 `127.0.0.1:<nginx 端口>`，`r.Cores["nginx"]` 存在；用 fake runtime 记录收到的 State。
  - `TestNoGuardRoutesNginxInactive`：无守卫入站 → `r.Cores` 不含 nginx，用户核心 target 原样。
  - `TestGuardWithoutNginxRuntimeFails`：有守卫入站、未装 nginx → render 错误含 `sni_guard_core_missing`。
  - `TestGuardPortStableAcrossRenders`：连续 render 两次端口相同。
  - `TestGuardPortAdoptedFromHandoverMaterial`：`RestoreStartup` 收养材料中的端口 40123 → 之后 render 用 40123。
  - `TestCoreRuntimeUnknownNameErrors`：`coreRuntime("foo")` 返回错误。
  - `TestConfigAllowsFourCores`：`cores` 含 xray、sing-box、gost、nginx 时加载成功，5 个时失败。
- [ ] **Step 2：实现** 上述改动和 nginx 交接文件。
- [ ] **Step 3（批量验证时）：** `go test ./internal/agent/...`。

### Task 7：安装、更新脚本

**Files：**
- Modify: `deploy/linux/install.sh:24,85,102-107,258-293,436-497,573,719-731`、`deploy/linux/node-install.sh:53,124,288-314,650`、`deploy/linux/service.sh:523-559`、`deploy/linux/update.sh:874`

- [ ] **Step 1：** `--core nginx` 加入白名单（amd64、arm64）；固定 `QUI_NGINX_VERSION` 和摘要来自同包 `SHA256SUMS`；支持 `--core-bundle`；解包检查后用 `nginx -V` 打印版本；安装记录和更新路径表加 nginx。安装顺序放在用户核心之后（运行顺序由 Task 6 决定）。
- [ ] **Step 2（批量验证时）：** 在 192.168.5.36 上 `install.sh --node … --core xray --core nginx` 离线安装，确认 `cores.json.enc` 含 nginx，Agent 上报 `nginx_core_supported`；`update.sh` 快照包含 nginx 路径。

### Task 8：面板后端

**Files：**
- Create: `migrations/<N>_nginx_core_supported.sql`（`ALTER TABLE nodes ADD COLUMN nginx_core_supported INTEGER NOT NULL DEFAULT 0`），更新 `migrations/checksums_test.go`
- Modify：
  - 能力存储：`internal/panel/node/control.go:424-425`、`node/repository.go:100-101,441,452`、`node/identity_recovery.go:108,234`、`node/recovery.go:29`、`system/backup/multi_core.go:28`
  - 核心管理：`deployment/core_updates.go:123,160-180`、`deployment/core_releases.go:31,202-238`（nginx 走 qui `SHA256SUMS`）、`deployment/core_remove.go:86-90,295`、`deployment/task_history.go:59`、`node/runtime_snapshots.go:173,179`、`system/backup/core_updates.go:18-41`
  - 校验：`internal/panel/proxy/multi_core.go`（新增 `ValidateInboundSNIGuard`），在 `ValidateInboundServerSettings` 的三个调用处（保存、`proxy.Snapshot`、`deployment.validateStateCoresTx`）同时调用
  - 预设：`internal/panel/system/reality_presets.go:27-34`
  - 守卫状态和告警：心跳中 nginx 的 `guard_targets` 存入运行快照（随 `RuntimeSnapshot` 输出给 Web）；连续失败达到阈值时调用 `notification.Worker.Alert`（`worker.go:152`）新类型 `sni_guard_target`，标题「Reality 握手目标异常」，正文含域名、目标、连续失败次数、最近错误；恢复后再失败才再次告警
- Test：对应包 `_test.go`

**Interfaces：**
- Consumes：Task 2 错误和字段；Task 3 proto 字段
- Produces：
  - `func ValidateInboundSNIGuard(c *pb.Capabilities, nginxSupported bool, settings desiredstate.ProtocolSettings, publishing bool) error`：`SNIGuard` 为 false 时直接通过；`!nginxSupported` 时返回 `sni_guard_core_unsupported`；`publishing` 且节点能力里没有已启用的 nginx 核心时返回 `sni_guard_core_missing`。保存时传 `publishing=false`；`proxy.Snapshot`、`deployment.validateStateCoresTx`（含回滚）传 `true`。
  - `RealityPreset.SNIGuard bool \`json:"sniGuard"\``
  - API：`RuntimeSnapshot` 的节点核心项新增 `guardTargets[]{serverName,target,latencyMs,lastError,consecutiveFailures,checkedAt}`
  - 发布预览按节点新增 `guardRoutes[]{serverName,target}`，由 `desiredstate.State.GuardRoutes()` 生成

- [ ] **Step 1：写测试**
  - `TestHelloStoresNginxCoreSupported`：Hello 带该标志 → 列为 1；备份往返保留。
  - `TestNginxInstallRequiresCapability`：未上报时安装任务被拒；已上报时 amd64、arm64 都可以。
  - `TestRemoveNginxBlockedByGuardedInbound`、`TestRemoveNginxBlockedByDisabledGuardedInbound`：草稿或已发布中存在守卫入站（含停用）→ `core_in_use`。
  - `TestSaveGuardedInboundNginxSupportedNotInstalled`：节点上报 `nginx_core_supported`、未装 nginx → 保存成功，发布返回 `sni_guard_core_missing`。
  - `TestSaveGuardedInboundNginxUnsupported`：节点未上报 → 保存返回 `sni_guard_core_unsupported`。
  - `TestPublishRejectsGuardConflictAndSharedDomain`：错误码透传 `sni_guard_conflict`、`sni_guard_shared_domain`。
  - `TestRealityPresetSNIGuardRoundTrip`：PUT/GET 保留 `sniGuard`。
  - `TestGuardTargetAlertOncePerFailureEpisode`：同一目标连续失败超过阈值只告警一次；恢复后再失败再告警一次。
  - `TestRollbackToGuardedRevisionWithoutNginxRejected`：节点已移除 nginx，回滚到含守卫入站的历史修订 → `sni_guard_core_missing`。
  - `TestPreviewShowsGuardRoutes`：发布预览返回该节点的守卫路由（域名 → 目标），不含端口和密钥。
- [ ] **Step 2：实现** 以上改动。告警阈值取实现者定的 Agent 连续失败次数（建议 3，即约 3 分钟），面板按 `consecutive_failures` 跨阈值的边沿触发。
- [ ] **Step 3（批量验证时）：** `go test ./internal/panel/... ./migrations/...`。

### Task 9：Web

**Files：**
- Modify：`web/src/modules/nodes/api.ts:41,87,246`、`nodes/coreInstallOptions.ts:14-24`、`nodes/coreSummary.ts:34,46,121`、`system/components/NodeVersionPanel.vue:675-701,1125,1242,1337-1370,1572`、`system/coreUpdatesApi.ts:16`、`system/coreReleases.ts:36`、`proxy/components/node-editor/NodeProtocolFields.vue`（Reality 区）、`proxy/components/node-editor/serverSettingsModel.ts`、`system/components/RealityPresetsPanel.vue`、`system/realityPresetModel.ts`、`system/settingsApi.ts`；节点详情的核心状态展示（`coreSummary.ts` 的使用处）；发布预览中显示守卫路由
- 用户协议路径里排除 nginx（照 GOST：`nodeEditorModel.ts:31,356-375`、`NodeEditorDrawer.vue:211,288`、`NodeAdvancedFields.vue:15`、`proxy/quickRelay.ts:85`、`ServerNodes.vue:6`、`ServerNodeSummary.vue:7`）
- Test：同目录现有 `*.test.ts`

**Interfaces：**
- Consumes：Task 8 的 API 字段

- Create：`web/src/modules/system/useCoreInstall.ts`：从 `NodeVersionPanel.vue:675-701,1572` 的添加核心流程中抽出，供「代理核心」页和入站开关共用。签名 `installCore(nodeId: string, component: CoreName): Promise<CoreUpdateTask>`：自动填写固定发布信息（`coreReleases.ts`），节点无修订时先调基础修订接口，再调 `coreUpdatesAPI.queue`。另提供 `watchCoreTask(taskId)`，返回 状态（queued/running/success/失败码）。
- Create：`web/src/modules/proxy/components/node-editor/SniGuardToggle.vue`：开关、确认框和安装状态。

- [ ] **Step 1：写测试**
  - `serverSettingsModel` 往返 `sni_guard`。
  - `SniGuardToggle`：Reality 入站下始终渲染。
    - 节点已启用 nginx：点击直接开启，不弹框。
    - 节点 `nginxCoreSupported=true` 但未安装：点击弹框，文案「开启防偷流量需要在该节点安装 Nginx（Reality 防偷守卫）」，按钮「安装并开启」/「取消」。确认后调用 `installCore(nodeId,'nginx')`，开关为开，状态显示「安装中」；任务失败时显示原因和「重试」；取消后开关为关、未调用安装。
    - 节点 `nginxCoreSupported=false`：弹出提示「该节点 Agent 版本过旧，需先升级 Agent 才能安装 Nginx」，附「去升级」链接，开关为关。
  - 预设一键填入带 `sniGuard=true`、节点未装 nginx 时，走同一个确认流程。
  - `useCoreInstall` 抽出后，「代理核心」页添加核心的现有测试保持通过（不改期望值）。
  - `coreInstallOptions` 列出 nginx，含 amd64 和 arm64；`nginxCoreSupported=false` 时不列出。
  - `coreSummary` 把 nginx 的 guardTargets 显示为「域名 → 目标：xx ms」，失败时显示最近错误。
- [ ] **Step 2：实现** 开关文案「防偷流量（SNI 守卫）」和一句说明：「握手只放行本入站的伪装域名，防止节点被当作 CDN 中转」；核心显示名「Nginx（Reality 防偷守卫）」。发布按钮遇到 `sni_guard_core_missing` 时，显示「Nginx 守卫尚未安装完成」，并给出当前安装状态。
- [ ] **Step 3（批量验证时）：** `npm --prefix web run test`（或项目现有的前端单测命令）和类型检查。

### Task 10：文档、真实核心与实机验收

**Files：**
- Modify：`docs/project-spec.md`（§4.4、Reality 入站字段约 280 行、§22.2、§23、§27.4、§27.19、§28、§29.2）、`docs/protocol-support-matrix.md` Reality 小节、`docs/deployment.md`（多核心安装和固定版本）、`docs/operations.md`（新增「Nginx 守卫运维与排障」：查看守卫状态、上游延迟高时检查节点 DNS，尤其 CloudFront 按解析选边缘）、`docs/architecture.md` 多核心一行、`docs/changelog.md`；`scripts/real-core-packages.sh:28`、`scripts/ci-real-core-test.sh:25` 加 `NGINX_BINARY`

- [ ] **Step 1：** 同步以上文档。
- [ ] **Step 2（Owner 同意后）：** 统一跑 `bash scripts/quick-check.sh --release`；在 192.168.5.36 上带 `XRAY_BINARY`、`SINGBOX_BINARY`、`NGINX_BINARY` 跑 nginx 和 multi 的真实核心测试。
- [ ] **Step 3（Owner 同意后）：** t3 实机验收：装 nginx 核心，开启一个 Reality 入站的守卫（CF 域名），重复设计 §7 的 2、3、6 项；把 nginx 进程杀掉，确认 Supervisor 拉起、告警出现；记录到 `docs/changelog.md`。
