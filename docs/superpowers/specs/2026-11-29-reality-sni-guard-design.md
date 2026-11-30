# Reality 握手目标走 CDN + Nginx SNI 守卫（防偷流量）设计

日期：2026-11-29　状态：草案，待 Owner 审批　目标版本：暂定 v1.13.0（最新正式版 v1.12.6）；在工作区现有未提交改动提交后，从新的 main 开始（我的决定）

## 1. 背景与目的

2026-11-28 实测：香港节点（t3，155.117.82.80）的 Reality 握手目标是 `ai-xw.axak.de`，解析到德国 5.45.96.43。REALITY 服务端对**每一条**连接都先拨号握手目标、转发 ClientHello 并等待目标回完 ServerHello…Certificate 才继续（源码 `XTLS/REALITY tls.go` `Server()`：先 `DialContext(config.Dest)`，失败直接关客户端；认证通过后 `target.Close()`）。香港→德国 RTT 238 ms、握手 0.48 s，于是每条新连接额外多 ~0.5 s。

- Xray 客户端（Passwall、v2rayN）XHTTP 复用连接，只付一次代价，体感正常。
- mihomo（OpenClash，现在只有 mihomo 内核）每条代理连接都新建 Reality 连接，实测 0.6–2.5 s/次，体感“延迟高很多”。

Owner 决定：让握手目标可以是**开了 CDN 的域名**，各地节点就近握手；同时用 **Nginx 按 SNI 只放行自己的域名**，避免节点被扫描后当作免费 CDN 中转（Xray issue #2360、官方示例 `VLESS-TCP-REALITY (without being stolen)` 描述的问题）。

已确认的事实：
- Cloudflare 拒绝跨站点 SNI/Host 不一致（SNI=discord.com，Host=cdnjs/digitalocean/speed.cloudflare.com，HTTP/1.1 与 HTTP/2 均 403，HKG 边缘，2026-11-28）。
- AWS CloudFront 同样拒绝跨 distribution 的 SNI/Host 不一致（duolingo ↔ d1.awsstatic.com、docs.aws.amazon.com，双向，HTTP/1.1 与 HTTP/2 均为 `421 Misdirected Request`，正文 “The distribution does not match”，HKG 边缘，2026-11-29）。
- 因此对这两家 CDN，只校验 SNI 就足以挡住“借你的 SNI、换他的 Host”。**前提是白名单域名是自己的自定义域名。** 平台共享域名（`*.cloudfront.net`、`*.workers.dev`、`*.pages.dev` 等）由所有租户共用同一张通配证书，这个结论未验证，不能当作守卫目标（见 §6.2）。
- 其他 CDN 未验证，使用前须按阶段 0 第 4 项先测。
- 守卫在 Reality 的**关键路径**上：守卫或其上游不可用 = 该入站全部新连接失败。

## 2. 目标

1. Reality 入站可开启「防偷流量（SNI 守卫）」：核心的握手目标改为本机 Nginx 守卫，守卫只把 SNI ∈ 该入站 `server_names` 的连接原样（TCP 透传，不解密）转给 `handshake_target`，其余 SNI（含无 SNI）回标准 TLS 拒绝。
2. Nginx 由 qui 自建静态二进制，作为新核心 `nginx` 安装/更新/移除，与 GOST 同级：Agent 子进程、同一修订覆盖、全部校验后依序切换、失败倒序回滚、受监督自动恢复、参与 Agent 更新交接。
3. 守卫只监听 `127.0.0.1`，不需要 root，不占公网端口，NAT 机可用。
4. 健康可见：守卫存活 + 逐个白名单域名的「握手目标延迟」探测，失败按核心不健康走现有告警；面板节点页可看到延迟（顺带解决“看不到握手目标慢”的老问题）。
5. Xray 与 sing-box 两种用户核心都支持（sing-box Reality 握手服务器是 TCP host:port，可指向本机端口）。
6. 客户端、订阅完全不变。

## 3. 非目标

- 自动识别握手目标是否在 CDN 上并提示（以后再做）。
- Xray 回落限速 `limitFallback*`（官方称其为特征、不建议启用）。
- Xray 内置 dokodemo 白名单方案。
- 托管“偷自己”的伪装站、为伪装站下发证书。
- 非 Reality 入站、GOST 的任何改动、Windows。

## 4. 反目标（技术上能跑也算失败）

- 守卫缺失或不健康时**静默改为直连** `handshake_target`。必须失败可见（发布拒绝、核心不健康、告警）。
- 非白名单 SNI 被**静默断开**（读完 ClientHello 直接 FIN/RST）。必须回一个普通 Web 服务器会回的 TLS 拒绝。
- 守卫监听公网地址，或在节点上留下系统 Nginx、占用 80/443、改动用户已有的 Nginx。
- 记录探测者的 IP 或 SNI 明细（qui 只审计域名元数据；守卫 `access_log off`）。
- 需要客户端更新订阅才能开启或关闭守卫。

## 5. 方案对比

| 方案 | 做法 | 取舍 | 结论 |
|---|---|---|---|
| A. Xray 内置白名单 | Reality target → 本机 dokodemo-door + 嗅探 + 路由，非白名单 blackhole | 无额外进程；但非白名单是直接断开，最易被探测；sing-box 要另写一套 | 不选 |
| **B. qui 自建静态 Nginx 作为新核心** | stream `ssl_preread` 按 SNI 分流，非白名单转本机拒绝监听（`ssl_reject_handshake`） | 借用 Nginx 常见特征（RPRX 推荐 Nginx 的原因）；版本、模块统一；要维护一条 C 构建流水线 | **选用（Owner 2026-11-29 确认）** |
| C. 系统包管理器的 Nginx | 依赖发行版 nginx | 版本/模块不统一，部分无 stream；默认站点占 80；Debian/Alpine 分别处理 | 不选 |
| D. 偷自己 / 偷同 ASN | 握手目标换成本机站或邻居站 | 根本不需要守卫；与本需求并行可用 | 本设计范围外 |

## 6. 设计

### 6.1 数据模型

- `pkg/contracts/desiredstate.RealityServerSettings` 新增 `SNIGuard bool \`json:"sni_guard,omitempty"\``。只对 `security=reality` 的入站有效。缺省 false，旧修订、旧数据语义不变，不需要数据迁移。
- 守卫端口：**由 Agent 本地分配**，面板不分配、不存储。用 MultiRuntime 已有的私有端口分配器（`internal/agent/core/ports.go` `PortAllocator.Allocate`，只在 127.0.0.1 上使用；与入站端口互斥，Agent 生命周期内保留，交接时 `AdoptPrivatePorts` 收养）。nginx 先渲染、分配端口，用户核心渲染时读取同一端口（`multi.go` 已有跨核心共享私有端口的第二遍渲染）。（我的决定）
  - 理由：守卫只监听回环地址。面板的 `allocatePorts` 依赖节点公网端口范围，范围为空的节点会直接 `no_free_port`；而 Agent 私有端口本来就是为本机内部监听设计的。代价是发布预览看不到具体端口号，只显示守卫路由。
- 新核心名 `desiredstate.CoreNginx = "nginx"`：`KnownCore` 加入，`CarriesUsers` 排除（永不成为主核心）。
- 能力：`Hello.nginx_core_supported`（proto 取下一个空闲字段号），面板存 `nodes.nginx_core_supported`（新列，迁移号取实现时 main 上的下一个空闲号；当前工作区未提交的 `0167_service_set_folders.sql` 属于另一项进行中的工作，本功能排在它提交之后）。完全照 GOST 的逐核心旗标模式，不在本次泛化成列表。
- Reality 预设（§27.19）新增 `sniGuard bool`，编辑器一键填入时一并复制。

### 6.2 校验规则（面板 + `desiredstate.Validate`）

- `sni_guard=true` 时要求 `security=reality`，否则 400。
- 保存草稿：节点上报 `nginx_core_supported` 即可保存，nginx 已装未装都行，以配合“安装并开启”。未上报时拒绝 `sni_guard_core_unsupported`（中文说明：该节点 Agent 需先升级）。
- 发布（含回滚）：节点必须已启用 `nginx` 核心，否则拒绝 `sni_guard_core_missing`（中文说明：Nginx 守卫尚未安装完成）。
- `sni_guard=true` 时，`server_names` 和 `handshake_target` 的主机名不得落在 CDN 平台共享域名后缀下，否则拒绝 `sni_guard_shared_domain`。固定清单首版为 `cloudfront.net`、`workers.dev`、`pages.dev`，放在 `desiredstate` 一处维护。（我的决定）理由：共享通配证书下，“SNI 与 Host 不一致就拒绝”可能不成立，守卫形同虚设。
- 同一节点内，同一 server name 只能对应一个 `handshake_target`。多个守卫入站映射冲突时拒绝 `sni_guard_conflict`。
- 核心移除：节点存在任何启用守卫的入站（草稿或已发布、启用或停用）时拒绝 `core_in_use`。
- 回滚到需要守卫、但节点已移除 nginx 的历史修订：同现有“已移除核心”规则，明确拒绝。

### 6.3 Agent：`nginx` 核心

**激活规则（GOST 模式套不上的地方）**：nginx 没有自己的入站。`ForCore(CoreNginx)` 新增分支：从所有用户核心的入站里收集 `enabled && security=reality && sni_guard` 的入站，生成守卫路由表 `[{server_names, handshake_target}]`。表非空即激活；表空时 nginx 不渲染、不启动，但核心仍保持已安装状态（同其他核心无入站时）。`multi.go` 中“无启用入站不渲染”（209–218 行）对 nginx 改用路由表判断。

**切换顺序**：MultiRuntime 固定让 `nginx` 排在用户核心**之前**，与安装顺序无关。开启守卫时，守卫先就绪，Xray/sing-box 再指向它；失败倒序回滚沿用现有逻辑。关闭守卫时，用户核心切走后守卫随之关闭；中间的瞬断窗口与核心重启本身相同，可接受。

**渲染（用户核心）**：入站 `sni_guard=true` 时，Xray `realitySettings.target`、sing-box `handshake.server/server_port` 改为 `127.0.0.1:<守卫端口>`。`server_names`、密钥、Short ID 不变。

**渲染（nginx.conf，运行目录 `runtime/nginx/`）**：
- `daemon off; master_process on; worker_processes 1;`。pid、临时目录、错误日志都在运行目录，以 `proxy-agent` 账号运行。
- `stream { server { listen 127.0.0.1:<端口>; ssl_preread on; proxy_pass $guard_upstream; } }`，`map $ssl_preread_server_name $guard_upstream`：白名单域名 → 对应 `handshake_target`，`default` → 本机拒绝监听（运行目录 unix socket）。
- 拒绝监听：`ssl_reject_handshake on`（发 TLS alert）。具体走 stream ssl 还是 http ssl 由实现者按所选 Nginx 版本定。最终回应形态以阶段 0 实测为准。
- 上游是域名，必须运行时解析：`resolver` 取节点 `/etc/resolv.conf` 的 nameserver（含 systemd-resolved 127.0.0.53），`valid=60s`。没有可用 nameserver 时渲染失败并报错，不写死公共 DNS。注意 CloudFront 按 DNS 解析结果选边缘节点：节点用的递归 DNS 离得远，可能被分到远处的边缘。上游延迟探测会暴露这个问题，运维文档里要写明排查方法。
- `access_log off`。`error_log` 落文件，并入 Agent 日志轮转（参照 GOST `error_log_linux.go`）。
- `preread_buffer_size`、`preread_timeout`、`proxy_connect_timeout` 取 Nginx 常见值，实现者定，写进代码注释。

**校验**：`nginx -t -c <file> -p <runtime>`，输出截断（参照 GOST `Validate`）。

**应用**：沿用 GOST“校验 → 停旧子进程 → 启新 → 稳定检查，不稳定则恢复上一版”的模式（`gost/adapter.go` 163–205）。已建立的隧道不依赖守卫（REALITY 握手后关闭 target），重启只影响切换那一瞬间正在握手的连接。

**健康分两类**（我的决定）：
1. **守卫自身故障 = 核心不健康**：子进程退出、本机端口不再由该 pid 监听（参照 GOST `listenerHealth`），或随机 SNI 探测没有收到拒绝（说明守卫配置失效）。这类故障走现有 Supervisor 恢复、核心告警，并计入发布后的稳定检查。
2. **上游（握手目标）故障 = 非致命，只告警和上报**：每 60 s 经守卫对每个白名单域名发 TLS 1.3 ClientHello，期望拿到合格 ServerHello，记录耗时（= 握手目标延迟）和最近错误，随 `CoreStatus` 上报。连续失败（阈值由实现者定）时发节点告警，正文写明域名、失败次数和原因。这类故障**不**触发重启、**不**阻塞 Supervisor 对其他核心的 refresh（`supervisor.go` 现有 `if unhealthy { continue }`）、**不**计入发布稳定检查。
   - 理由：CDN 或目标站故障靠重启 nginx 修不好，反而会拖住同节点其他核心，或者让一次正常发布被回滚。需要在 CoreStatus 和告警链路里新增“非致命异常”这一类。
3. 不做流量统计（`SupportsAccountTelemetry=false`，同 GOST）。被拒连接计数属锦上添花，实现者可选；如果做，只计数，不记 IP 和 SNI。

**交接**：参与 Agent 更新交接（照 `gost/handover_linux.go` 的依赖摘要、claim、adopt），Agent 升级不重启 nginx。

**其他必须改的硬编码**（调研清单）：`core/names.go` `CoreNames`、`control/core_membership.go` `coreRuntime()`（现在 default 落到 xray，必须加 case；未知名应报错）、`configuration/config.go:85` 与 `inventory.go:57` 的“最多 3 个核心”改为 4、`agentprocess/process.go:262`、`control/replacement_drain.go:92`、`platform/config/config.go:259`。

### 6.4 构建与分发

- `scripts/build-nginx.sh`，以 `build-singbox.sh` 为模板：固定 Nginx 稳定版和 OpenSSL 版本及源码摘要，在隔离目录用 musl 静态工具链编译 amd64、arm64；`readelf` 确认无 INTERP/NEEDED；生成 `.provenance.txt`；可复现 tar。
- 模块最小化：`--with-stream --with-stream_ssl_module --with-stream_ssl_preread_module`，加上拒绝监听需要的 ssl 模块，其余 http 模块尽量去掉。具体 configure 参数由实现者定。
- 产物 `nginx-<版本>-qui.<序号>-linux-<arch>.tar.gz` 进入 `SHA256SUMS`，发布流程同 qui sing-box。`pkg/contracts/release` 的 qui 资产正则、URL 前缀、`CoreComponent`、固定版本表都要加 nginx。
- 安装器：`install.sh`、`node-install.sh` 接受 `--core nginx`（排在用户核心之后的安装顺序不影响运行顺序），支持 `--core-bundle`；`service.sh` 安装记录白名单、`update.sh` 核心路径表都要加。
- 面板「代理核心」：nginx 只有 qui 来源，发布信息走 qui `SHA256SUMS` 自动填写；amd64、arm64 都可装；需要 `nginx_core_supported`。

### 6.5 面板与 Web

- 入站编辑器 Reality 区：开关「防偷流量（SNI 守卫）」+ 一句说明，**只要是 Reality 入站就始终显示**。这是 Owner 2026-11-29 明确要求的例外，不适用“不可用就隐藏”的规则。打开开关时：
  - 节点已启用 nginx 核心：直接打开。
  - 节点未安装但可以安装（上报 `nginx_core_supported`，架构为 amd64 或 arm64）：弹出确认框「开启防偷流量需要在该节点安装 Nginx（Reality 防偷守卫）」，按钮「安装并开启」/「取消」。确认后，用 qui 固定版本自动填写的发布信息排队安装任务（节点没有修订时先发布基础修订，流程同「代理核心」页），草稿里的开关置为开启，开关旁显示安装状态：安装中、安装失败（附原因和「重试」）、已安装。取消则开关保持关闭。
  - 节点无法安装（Agent 未上报 `nginx_core_supported`）：提示「该节点 Agent 版本过旧，需先升级 Agent 才能安装 Nginx」，附「去升级」入口跳到节点版本页，开关保持关闭。（我的决定）
  - 已开启的入站在节点失去 nginx 时仍显示当前值，发布时由校验报错。
  - 安装逻辑从「代理核心」页的添加核心流程中抽出，两处共用。
- Reality 预设面板：新增同名开关。
- 节点「代理核心」页：nginx 可安装、更新、移除；文案标明“Reality 防偷守卫”。
- 节点详情：守卫健康 + 每个白名单域名的握手目标延迟和最近错误。
- 发布预览：显示守卫路由（域名 → 目标），不显示端口和密钥。
- 订阅、客户端导出：不变。
- 备份恢复：新列、预设字段、nginx 固定版本表随整库往返（参照 `system/backup/core_updates.go` 和 `multi_core.go`）。

### 6.6 兼容

- 下限仍是 v1.7.5。旧 Agent 不上报 `nginx_core_supported`：开关仍显示，打开时提示先升级 Agent；「代理核心」页不列出 nginx；保存和发布都拒绝。
- 已有入站、修订、预设：`sni_guard` 缺省 false，行为不变。
- 不保留任何“旧调用方”兼容层。

## 7. 阶段 0：t3 手工验证（编码前，产物可丢弃）

用手工编译或下载的 Nginx，在 t3 上搭“Xray Reality → 本机 Nginx ssl_preread → CF 域名”，逐项记录：

1. 守卫停止后，认证用户新连接是否立即失败（源码已表明会，实测确认现象和错误）。
2. 开启 CDN 后的握手目标延迟，以及 OpenClash（mihomo）对该节点的延迟，与现状对比。
3. 用他人 CF 域名作 SNI 经节点访问：被守卫拒绝。
4. SNI=我方域名、Host=他人站点：Cloudflare 返回 403、CloudFront 返回 421（用我方真实 distribution 和域名复核）。如果要用其他 CDN，在这里补测同一项。
5. ECH：外层 SNI 填我方域名、内层藏他人域名，CF 是否接受。测不了就记为遗留风险。
6. 非白名单 SNI 的回应形态：`ssl_reject_handshake` 的 alert，对比真实 CF 边缘和普通 Nginx 站对未知 SNI 的回应，确定最终拒绝方式。
7. sing-box Reality 握手指向本机守卫端口是否正常。
8. mihomo chrome 指纹（X25519MLKEM768，ClientHello 跨两个 TCP 段）经 `ssl_preread` 是否被完整读取。

**退出条件**：1–4、7、8 符合预期；5、6 的结论写回本文档。第 3 项或第 8 项不成立则停下重新设计。

## 8. 测试与验收（按 AGENTS.md，新增测试和运行测试需 Owner 逐次同意）

- 单元：desiredstate 校验（冲突、缺核、非 Reality）、ForCore 守卫路由推导、nginx.conf 渲染（resolver、map、拒绝监听、日志关闭）、Xray/sing-box target 改写、私有端口在 nginx 与用户核心间共享、上游故障不触发重启也不阻塞 refresh、预设往返、备份往返。
- 真实核心（本地 Linux 测试机 192.168.5.36）：Xray 和 sing-box 各一条“守卫 → 本机 TLS 1.3 站”的端到端；非白名单被拒；nginx 崩溃后恢复；交接不重启 nginx。
- 实机验收（t3）：重复阶段 0 的 2、3、6 项，记录到 `docs/changelog.md`。

## 9. 文档同步

- `docs/project-spec.md`：§4.4 代理核心、Reality 入站字段（约 280 行）、§22.2、§23、§27.4 节点能力、§27.19 预设、§28 Hello 字段、§29.2 节点安全。
- `docs/protocol-support-matrix.md` Reality 小节。
- `docs/deployment.md` 多核心安装与固定版本、`docs/operations.md` 新增“Nginx 守卫运维/排障”。
- `docs/architecture.md` 多核心一行。

## 10. 留给实现者

nginx.conf 中各超时和缓冲值、拒绝监听的具体模块、健康探测的连续失败阈值、`build-nginx.sh` 的 configure 参数与工具链获取方式、被拒计数是否实现、UI 文案细节。
