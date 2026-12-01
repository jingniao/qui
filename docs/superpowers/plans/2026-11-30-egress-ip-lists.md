# 按名单选择出口 IP 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 「服务器强制出站 IP」与「核心出站源 IP」各增加 全部 / 只有名单里的 / 除了名单里的 三种模式和各自的名单，分别控制整机流量与代理用户直连流量的源地址。

**Architecture:** 面板在 `nodes` 表保存模式与名单，发布时把规则集展开进期望状态 `Network`。Agent 侧分两条线：整机流量由 host-network helper 渲染 nft 目的地址集合；代理流量由 Xray（loopback 二次路由）和 sing-box（`logical` 且规则）把命中名单的直连导向绑定源地址的直连克隆。节点名单选中的连接打专用 socket 标记，nft 按标记豁免。

**Tech Stack:** Go（面板、Agent、helper）、SQLite 迁移、protobuf、nftables、Xray-core、sing-box、Vue 3 + TypeScript。

**Spec:** `docs/superpowers/specs/2026-11-30-egress-ip-lists-design.md`

## Global Constraints

- 模式取值：期望状态与 API 中只用 `""`（全部）、`only_listed`、`except_listed`；数据库默认 `'all'`，读出时映射为 `""`。
- 兼容 v1.7.5：新期望状态字段全部 `omitempty`；模式为全部且无名单时 `State` 序列化字节与改动前一致。
- 能力门控，不降级：节点名单要求节点所有启用的 Xray/sing-box 核心上报 `egress_list_supported`；服务器名单要求 Agent 上报 `host_source_list_supported`（helper 声明 feature `host_list`）。错误码：`egress_list_unsupported`、`egress_list_unsupported_core`（GOST）、`host_source_list_unsupported`。
- 上限：服务器名单手写条目 ≤1000，其中域名 ≤256，只允许精确域名与 IP/CIDR；节点名单手写条目 ≤2000（`desiredstate.MaxPolicyMatchers`），展开后 ≤50000（`MaxExpandedPolicyMatchers`），规则集引用 ≤`MaxPolicyRuleSets`；helper 每族集合元素 ≤8192。
- 域名解析周期 5 分钟；解析结果保留 30 分钟（以最近一次出现时间计）。
- 面板控制地址豁免规则必须排在名单规则之前。
- 界面文案固定：「所有流量都用这个 IP」「只有名单里的用这个 IP」「除了名单里的，都用这个 IP」；服务器名单提示「域名按定时解析结果匹配，CDN 网站可能有漏判；只匹配该域名本身，不含子域名」。
- 迁移编号 0169，文件 `migrations/0169_egress_lists.sql`。
- Owner 规则：测试只在 GitHub Actions 运行，不在本地或 192.168.5.36 跑；新增测试方法须 Owner 明确同意（见交接说明）。本地每个任务只做 `go build ./...`、`go vet <包>`、`npm --prefix web run type-check`（前端任务）。全部任务完成后推分支，跑一次 GitHub 检查。
- 分支：从 `origin/main`（`d9b31c7`）新建 `feat/egress-ip-lists`。未经 Owner 要求不推送、不打 tag。

## Review Focus

1. **旧 Agent 或旧 helper 收到名单配置**：应在面板保存或发布时被拒绝，并给出明确错误码；helper 严格解码也会拒绝未知字段，不能静默忽略后按"全部"执行。测试放在 Task 3、Task 5。
2. **服务器选「除了名单里的」，名单里没写面板地址**：Agent 连面板的连接仍不得改写（面板豁免在前）。测试放在 Task 4。
3. **首次发布时所有域名都解析失败**：发布照常成功，IP/CIDR 条目生效，心跳上报这些域名为 `pending`，面板显示「等待解析」。测试放在 Task 5。
4. **节点 IP 正好是系统默认源地址，同时设了服务器强制出站**：节点名单没选中的核心流量仍要被服务器规则改写（按标记豁免，不按地址）。测试放在 Task 4、Task 5。
5. **Xray 节点上，直连策略按域名匹配，名单里也写了域名**：发布前被拒绝，错误消息里写明是哪条策略，不会悄悄只生效一半。测试放在 Task 6、Task 3。

---

### Task 1: 契约——期望状态字段、名单校验、proto 字段

**Files:**
- Create: `pkg/contracts/desiredstate/egress_list.go`
- Modify: `pkg/contracts/desiredstate/network.go`（`Network`、`Empty`、`NetworkOrNil`、`Validate`、`OutboundNetwork`）
- Modify: `pkg/contracts/desiredstate/host_exemptions.go`
- Create: `pkg/contracts/policy/egress_list.go`
- Modify: `proto/agent.proto`，运行 `scripts/generate-proto.sh` 重新生成 `pkg/contracts/agentpb`
- Modify: 所有 `NetworkOrNil(` 调用方（`internal/panel/proxy/snapshot.go:105`、`internal/panel/proxy/service.go:135,366`、`internal/panel/deployment/baseline.go:53`、`internal/panel/proxy/server_egress.go:475`）
- Test: `pkg/contracts/desiredstate/egress_list_test.go`、`pkg/contracts/policy/egress_list_test.go`

**Interfaces:**
- Produces（desiredstate）:
  ```go
  const (
      EgressModeAll          = ""
      EgressModeOnlyListed   = "only_listed"
      EgressModeExceptListed = "except_listed"
      MaxHostListEntries     = 1000
      MaxHostListDomains     = 256
  )
  type EgressList struct {
      Domains  []string  `json:"domains,omitempty"`
      Suffixes []string  `json:"suffixes,omitempty"`
      Keywords []string  `json:"keywords,omitempty"`
      CIDRs    []string  `json:"cidrs,omitempty"`
      RuleSets []RuleSet `json:"rule_sets,omitempty"`
  }
  func (l EgressList) Count() int   // Domains+Suffixes+Keywords+CIDRs
  func (l EgressList) Empty() bool  // Count()==0 && len(RuleSets)==0
  // Network 新增字段：
  OutboundSourceMode string      `json:"outbound_source_mode,omitempty"`
  OutboundSourceList *EgressList `json:"outbound_source_list,omitempty"`
  HostSourceMode     string      `json:"host_source_mode,omitempty"`
  HostSourceList     *EgressList `json:"host_source_list,omitempty"`
  func NetworkOrNil(n Network) *Network          // 替换原四参数版本
  func (n Network) OutboundListed() bool          // OutboundSourceMode != ""
  func (n Network) HostListed() bool              // HostSourceMode != ""
  func (s State) ListedDirectOutbounds() []string // 节点名单模式下要克隆的 Direct 出站 ID
  ```
- Produces（policy）: `func ValidateEgressList(list *desiredstate.EgressList, host bool) error`：就地规范化，规则同 `validate`（域名用 `Domain(v,false)`，后缀去前导点，CIDR 掩码规范化）。`host=true` 时出现 Suffixes、Keywords 或 RuleSets 即报错，并检查 1000/256 上限；`host=false` 检查 `Count() ≤ MaxExpandedMatchers`、`len(RuleSets) ≤ MaxPolicyRuleSets` 及每个 `ValidateRuleSet`。
- Produces（proto）: `CoreCapability.egress_list_supported = 18`；`Capabilities.egress_list_supported = 35`、`Capabilities.host_source_list_supported = 36`；`Heartbeat.host_list_status = 40`；`message HostListStatus { int64 revision = 1; repeated string pending = 2; repeated string failed = 3; }`。

规则：
- `Network.Validate`：模式只能取三种值；模式非空时，对应 IP 必须已设（核心：`OutboundSourceIP`；服务器：IPv4 或 IPv6 至少一个），且名单非 nil、非空；模式为空时名单必须为 nil。
- `Empty()` 把四个新字段也计入判断。
- `OutboundNetwork(id)`：`OutboundListed()` 为真时，不再回落到节点级 `OutboundSourceIP`/`OutboundInterface`，出站自身的 `SourceIP`/`SourceInterface` 照常生效。
- `ListedDirectOutbounds`：返回 `Enabled && Protocol=="direct" && !UseHostNetwork && SourceIP=="" && SourceInterface==""` 的出站 ID，按 `Outbounds` 原有顺序。
- `ExtraHostExemptions`：`OutboundListed()` 为真时，不再跳过等于 `network.OutboundSourceIP` 的地址。

- [ ] **Step 1: 写测试**
  - `TestNetworkOrNilAllModeKeepsBytes`：`NetworkOrNil(Network{OutboundSourceIP:"192.0.2.1"})` 序列化后不含 `mode`/`list` 字样，且与改动前的 JSON 逐字节相同（`{"outbound_source_ip":"192.0.2.1"}`）。
  - `TestNetworkValidateModeRequiresAddressAndList`：分别覆盖模式已设但 IP 为空、名单为空、模式为空却带名单、模式取值非法，四种情况都返回错误。
  - `TestOutboundNetworkListedSkipsNodeFallback`：名单模式下，未知 ID 和普通代理出站得到空 `Network`；自带 `SourceIP` 的出站保留自己的值。
  - `TestListedDirectOutbounds`：内置 `direct` 与无源绑定的 Direct 资源入选；带 `SourceIP` 的、`UseHostNetwork` 的、已禁用的都排除。
  - `TestExtraHostExemptionsListedKeepsEqualAddress`：名单模式下，与节点 IP 相同的逐出站源 IP 仍出现在豁免列表中。
  - `TestValidateEgressListHostRejectsSuffix`、`TestValidateEgressListHostLimits`（第 257 个域名、第 1001 条都报错）、`TestValidateEgressListNormalizes`（`"Netflix.COM."` → `"netflix.com"`，`"10.1.2.3/8"` → `"10.0.0.0/8"`）。
- [ ] **Step 2: 实现上述签名，改 proto 并重新生成，更新所有 `NetworkOrNil` 调用方**（调用方一律传 `node.Node.Network()`，该方法由 Task 2 提供；Task 2 完成前先传内联构造的 `desiredstate.Network{...}` 四字段）。
- [ ] **Step 3: 本地 `go build ./...`、`go vet ./pkg/contracts/...`**，预期无输出。
- [ ] **Step 4: 提交** `feat(contracts): egress list modes in the node network`

### Task 2: 面板存储与设置 API

**Files:**
- Create: `migrations/0169_egress_lists.sql`
- Modify: `internal/panel/node/repository.go`（`Node` 结构、`columns`、`scan`）、`internal/panel/node/settings.go`、`internal/panel/node/handler_http.go:219-244`、`internal/panel/node/recovery.go:52-53`、`internal/panel/node/identity_recovery.go`
- Modify: `internal/panel/policy/repository.go:407-450`（`serviceReferences` 增加节点名单引用）、`internal/panel/policy/handler_http.go:111,175`
- Test: `internal/panel/node/settings_test.go`（已有则追加）、`internal/panel/policy/` 中现有的引用测试文件

**Interfaces:**
- Consumes: Task 1 的 `EgressList`、`ValidateEgressList`、模式常量。
- Produces:
  ```go
  // 面板存储形式（JSON 列），比期望状态多出 ServiceIDs，且不含 RuleSets
  type StoredEgressList struct {
      Domains    []string `json:"domains"`
      Suffixes   []string `json:"suffixes"`
      Keywords   []string `json:"keywords"`
      CIDRs      []string `json:"cidrs"`
      ServiceIDs []string `json:"serviceIds"`
  }
  // Node 新字段（API JSON 名在反引号内）
  OutboundSourceMode string           `json:"outboundSourceMode"`
  OutboundSourceList StoredEgressList `json:"outboundSourceList"`
  HostSourceMode     string           `json:"hostSourceMode"`
  HostSourceList     StoredEgressList `json:"hostSourceList"`
  func (n Node) Network() desiredstate.Network // 不展开 ServiceIDs；节点名单只带手写条目
  // SettingsInput 新增 *string / *StoredEgressList 四个可选字段，语义同现有字段：nil 表示不改
  ServiceReferences 新增 Nodes []Blocker `json:"nodes"`（节点 ID + 名称）
  ```

迁移内容：
```sql
ALTER TABLE nodes ADD COLUMN outbound_source_mode TEXT NOT NULL DEFAULT 'all' CHECK(outbound_source_mode IN ('all','only_listed','except_listed'));
ALTER TABLE nodes ADD COLUMN outbound_source_list_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE nodes ADD COLUMN host_source_mode TEXT NOT NULL DEFAULT 'all' CHECK(host_source_mode IN ('all','only_listed','except_listed'));
ALTER TABLE nodes ADD COLUMN host_source_list_json TEXT NOT NULL DEFAULT '{}';
```
同时把迁移头登记到 `migrations/checksums_test.go` 现有的清单里，做法同 0168。

保存规则（`networkSettings`）：
- 合并后执行 `Network().Validate()`，节点名单再用 `ValidateEgressList(host=false)` 校验手写条目（≤2000，即 `MaxPolicyMatchers`），服务器名单用 `host=true` 校验。
- `ServiceIDs` 必须存在且已启用，≤32。
- 模式切回全部时，名单清空保存。
- 校验失败返回 `ErrSettings`，HTTP 400 `invalid_node_settings`（沿用现有码），消息写明具体原因。
- 规则集被节点名单引用时，`DELETE /service-sets/{id}` 返回 409 `service_set_in_use`，`error.details.nodes` 列出这些节点。

- [ ] **Step 1: 写测试**
  - `TestUpdateSettingsEgressListRoundTrip`：保存 `only_listed` 和名单后读出一致，数据库中模式列为 `only_listed`。
  - `TestUpdateSettingsEgressModeNeedsAddress`：没设 IP 就选名单模式，返回 `ErrSettings`。
  - `TestUpdateSettingsHostListRejectsKeyword`。
  - `TestUpdateSettingsBackToAllClearsList`。
  - `TestServiceReferencesIncludesNodeList`：被节点名单引用的规则集删除时得到 409，且 `nodes` 中含该节点。
  - `TestNodeRecoveryCopiesEgressLists`：身份恢复后，四列与原节点一致。
- [ ] **Step 2: 实现**：迁移、仓储读写、HTTP 字段、引用检查、恢复复制；Task 1 中的临时调用方改为 `n.Network()`。
- [ ] **Step 3: 本地 `go build ./...`、`go vet ./internal/panel/node/ ./internal/panel/policy/`。**
- [ ] **Step 4: 提交** `feat(panel): store egress list modes per server`

### Task 3: 面板发布——规则集展开、能力门控、差异展示

**Files:**
- Modify: `internal/panel/policy/service.go`（新增展开方法）
- Modify: `internal/panel/proxy/snapshot.go:105`、`internal/panel/deployment/baseline.go:53`、`internal/panel/proxy/server_egress.go:475`（注入展开器）、`cmd/panel` 中的装配代码
- Modify: `internal/panel/node/outbound_source_gate.go`
- Modify: `internal/panel/deployment/diff.go:225`
- Modify: `internal/panel/node/multi_core.go:41`、`internal/panel/node/settings_contract.go:45`（透传新能力字段）
- Test: `internal/panel/node/outbound_source_gate_test.go`、`internal/panel/policy/` 新测试、`internal/panel/deployment/diff_test.go`

**Interfaces:**
- Consumes: Task 2 的 `Node.Network()`、`StoredEgressList`；Task 1 的 proto 能力字段。
- Produces:
  ```go
  // policy.Service
  func (s *Service) ResolveNetwork(ctx context.Context, n node.Node) (*desiredstate.Network, error)
  // 展开节点名单 ServiceIDs，native 判定沿用 s.nodeNative(ctx, n.ID)，规则复用 resolve 的展开逻辑（抽出共用函数，不复制代码）；
  // 展开后为空时返回错误 ErrEgressListEmpty（"名单引用的规则集都已停用或为空"）；
  // 展开后执行 policy.ValidateEgressList(host=false)。
  type NetworkResolver interface { ResolveNetwork(ctx context.Context, n node.Node) (*desiredstate.Network, error) }
  var ErrEgressListUnsupported     = errors.New("egress_list_unsupported")
  var ErrEgressListUnsupportedCore = errors.New("egress_list_unsupported_core")
  var ErrHostSourceListUnsupported = errors.New("host_source_list_unsupported")
  ```
- `RequireOutboundSourceSupport` 追加两项检查：
  - `OutboundListed()` 为真时，任一启用的 GOST 核心返回 `ErrEgressListUnsupportedCore`（"GOST 核心不支持按名单选择出口 IP"）；任一启用的 Xray/sing-box 核心未上报 `EgressListSupported`，返回 `ErrEgressListUnsupported`（"服务器「%s」的 Agent 不支持按名单选择出口 IP，请先升级 Agent"）。
  - `HostListed()` 为真且 `!c.GetHostSourceListSupported()` 时，返回 `ErrHostSourceListUnsupported`（"服务器「%s」的主机网络 helper 不支持服务器出站名单，请在该服务器上运行一次 qui-update --component agent"）。
- `diff.go` 把四个新字段加入 `publicFields`，名单按条目展示增删。

- [ ] **Step 1: 写测试**
  - `TestRequireOutboundSourceSupportEgressListOldCore`
  - `TestRequireOutboundSourceSupportEgressListGost`
  - `TestRequireOutboundSourceSupportHostListOldHelper`
  - `TestResolveNetworkExpandsServiceSets`：native 节点得到 `RuleSets`，非 native 节点得到展开后的域名。
  - `TestResolveNetworkEmptyAfterExpansion`：返回 `ErrEgressListEmpty`。
  - `TestDiffShowsEgressListChanges`
- [ ] **Step 2: 实现**：三个构建点改用 `NetworkResolver`，`cmd/panel` 装配时注入 `policy.Service`。
- [ ] **Step 3: 本地 `go build ./...`、`go vet ./internal/panel/...`。**
- [ ] **Step 4: 提交** `feat(panel): publish egress lists with capability gates`

### Task 4: helper——nft 目的地址集合与标记豁免

**Files:**
- Modify: `internal/agent/hostnet/hostnet.go`（`Desired`、`Validate`、`Render`、`helperFeatures`、新常量）
- Test: `internal/agent/hostnet/hostnet_test.go`、新文件 `internal/agent/hostnet/host_list_test.go`

**Interfaces:**
- Produces:
  ```go
  const FeatureHostList = "host_list"
  const ListEgressMark = 0x51554902       // 节点名单选中的连接
  const MaxHostListElements = 8192        // 每族
  // Desired 新增：
  HostListMode   string   `json:"host_list_mode,omitempty"`   // only_listed | except_listed
  HostListIPv4   []string `json:"host_list_ipv4,omitempty"`   // IP 或 CIDR
  HostListIPv6   []string `json:"host_list_ipv6,omitempty"`
  ListEgressMark bool     `json:"list_egress_mark,omitempty"`
  ```

渲染规则：
- `HostListMode` 非空时，在表内定义 `set host_list4 { type ipv4_addr; flags interval; auto-merge; elements = { ... } }`（v6 同理）。元素为空时省略 `elements` 行。
- `ListEgressMark` 为真时，链首（`ForcedEgress` 规则之前）加 `meta mark 0x51554902 return`。
- 现有每条 SNAT 规则（含 `ForcedEgress` 标记规则）末尾追加目的条件：`only_listed` 追加 ` ip daddr @host_list4`，`except_listed` 追加 ` ip daddr != @host_list4`（v6 用 `ip6` / `@host_list6`）。`panelMatch` 条件保持在目的条件之前。
- `Validate`：模式取值合法；模式非空时必须至少有一族强制 IP；元素须能解析为前缀或地址且族别匹配；每族不超过 `MaxHostListElements`；`ListEgressMark` 可以单独出现。
- 字段只在 helper 声明 `host_list` 后才写入；旧 helper 按现有严格解码拒绝未知字段。

- [ ] **Step 1: 写测试**（断言完整的 nft 文本，风格同现有 `hostnet_test.go`）
  - `TestRenderHostListOnlyListed`：输出包含 `set host_list4` 和 `ip daddr @host_list4 snat ip to 192.0.2.10`。
  - `TestRenderHostListExceptListedEmptySet`：集合无 `elements` 行，规则为 `ip daddr != @host_list4`。
  - `TestRenderHostListKeepsPanelExemptFirst`：`ip daddr != { <panel> }` 出现在 `@host_list4` 条件之前。
  - `TestRenderListEgressMarkReturnsFirst`：`meta mark 0x51554902 return` 是 postrouting 链的第一条规则。
  - `TestRenderHostListForcedEgressMarkRule`：标记规则同样带目的条件。
  - `TestDesiredValidateHostList`：族别不匹配、元素过多、模式非法、只设模式不设 IP，均报错。
  - `TestHelperFeaturesIncludeHostList`
- [ ] **Step 2: 实现。**
- [ ] **Step 3: 本地 `go build ./...`、`go vet ./internal/agent/hostnet/`。**
- [ ] **Step 4: 提交** `feat(hostnet): destination lists and list egress mark`

### Task 5: Agent——域名解析、helper 写入、刷新循环、心跳状态

**Files:**
- Create: `internal/agent/hostlist/resolver.go`
- Modify: `internal/agent/reconcile/hostnetwork.go`（`syncHostNetworkState`、新增刷新入口）
- Modify: `internal/agent/control/tuning.go:28`（上报 `HostSourceListSupported`）
- Modify: `internal/agent/control/control.go:1231` 附近（心跳附加 `HostListStatus`），以及刷新循环的启动处（同一文件中启动其他周期任务的位置）
- Modify: `internal/panel/node/control.go:1122`（校验）、`internal/panel/node/source_status.go`、`internal/panel/node/runtime_snapshots.go:60-163`（透传）
- Test: `internal/agent/hostlist/resolver_test.go`、`internal/agent/reconcile/hostnetwork_test.go`（已有则追加）、`internal/panel/node/source_status_test.go`

**Interfaces:**
- Consumes: Task 1 的 `Network.HostListed()`、`HostSourceList`、`OutboundListed()`；Task 4 的 `Desired` 新字段和 `FeatureHostList`。
- Produces:
  ```go
  package hostlist
  const RefreshInterval = 5 * time.Minute
  const Retention       = 30 * time.Minute
  type LookupFunc func(ctx context.Context, host string) ([]netip.Addr, error) // 默认 net.DefaultResolver.LookupNetIP(ctx,"ip",host)
  type Resolver struct { /* 缓存文件路径、LookupFunc、now func() time.Time */ }
  func NewResolver(cachePath string, lookup LookupFunc) (*Resolver, error) // 读取已落盘缓存；文件不存在视为空
  // Refresh 解析全部域名，更新最近出现时间，丢弃超过 Retention 的地址，并落盘
  func (r *Resolver) Refresh(ctx context.Context, domains []string) error
  // Snapshot 返回当前有效地址（不触发解析）与状态
  func (r *Resolver) Snapshot(domains []string) (v4, v6 []string, pending, failed []string)
  ```
  - 缓存文件：`filepath.Join(HostNetworkDirectory, "host-list-cache.json")`。该文件不会触发 path 单元，path 单元只监视 `desired.json`。
  - `pending`：从未解析成功的域名；`failed`：最近一次解析失败、但有旧结果的域名。
- `syncHostNetworkState`：
  - `HostListed()` 为真时，`HostListIPv4/6` 由名单中的 CIDR/IP 按族拆分，再并入 `Resolver.Snapshot` 的地址。发布不调用 `Refresh`。
  - 先读 helper 状态，未声明 `host_list` 时返回错误 `the host-network helper lacks destination list support; run qui-update --component agent`。
  - `OutboundListed()` 为真且设了服务器强制 IP 时，`ExemptIPv4/6` 置空，`ListEgressMark=true`，并调用 `hostnet.CheckForcedEgressMark()` 检查 SO_MARK 能力。
- 刷新：
  ```go
  func (r *Reconciler) RefreshHostList(ctx context.Context) error
  ```
  - 读取当前运行修订；没有服务器名单或名单中没有域名时直接返回。
  - 先 `Refresh`，有效地址集合与上次写入的不同才重写 `desired.json`，并等待 helper 状态。不做面板可达性自检，失败只写 Agent 日志。
  - 与发布路径共用同一把互斥锁（新增 `hostNetworkMu sync.Mutex`，`syncHostNetworkState` 和 `RefreshHostList` 都持有它）。
  - 控制循环每 `RefreshInterval` 调用一次；发布成功且新修订带域名时，额外立即异步刷新一次。
- 出口 IP 缺失检查（`internal/agent/reconcile/source_status.go`）在名单模式下继续检查节点 IP 与服务器强制 IP，不因模式改变而跳过。
- 心跳：`HostListStatus{Revision, Pending, Failed}` 只在运行修订有服务器名单时附带；列表按字典序，各最多 64 条。面板侧 `validateHostListStatus` 检查条数上限和域名语法，`runtime_snapshots` 透传为 `host_list_status`。

- [ ] **Step 1: 写测试**
  - `TestResolverRetention`：注入时钟，地址 31 分钟未再出现即移除，29 分钟仍保留。
  - `TestResolverPersistsAcrossRestart`：重新 `NewResolver` 后 `Snapshot` 与重启前一致。
  - `TestResolverPendingAndFailed`：首次失败计入 `pending`；先成功后失败计入 `failed`，且旧地址仍在。
  - `TestSyncHostNetworkHostListDoesNotWaitForResolution`：`LookupFunc` 阻塞，发布仍在超时内完成，desired 只含 CIDR 条目。
  - `TestSyncHostNetworkListedUsesMark`：节点名单模式加服务器强制 IP 时，desired 中 `ExemptIPv4==""` 且 `ListEgressMark==true`。
  - `TestSyncHostNetworkOldHelperRejectsHostList`
  - `TestRefreshHostListSkipsUnchanged`：地址集合不变时不重写 `desired.json`。
  - `TestValidateHostListStatusLimits`（面板侧）
- [ ] **Step 2: 实现。**
- [ ] **Step 3: 本地 `go build ./...`、`go vet ./internal/agent/... ./internal/panel/node/`。**
- [ ] **Step 4: 提交** `feat(agent): resolve server list domains and report their status`

### Task 6: Xray——节点名单渲染

**Files:**
- Create: `internal/agent/core/xray/egress_list.go`
- Modify: `internal/agent/core/xray/render.go`（`compileRouting` 之后调用）、`internal/agent/core/xray/network.go`（标记）、`internal/agent/core/xray/detect.go:78`（`caps.EgressListSupported = true`）、`internal/agent/core/xray/policy.go:90`（调用 `ValidateEgressList`）、`internal/agent/core/multi.go:107`、`internal/agent/control/tuning.go:21`（透传能力）
- Modify: `internal/agent/core/xray/access_log.go`（只在需要时修改，见下）
- Test: `internal/agent/core/xray/egress_list_test.go`、新的真实核心测试 `internal/agent/core/xray/egress_list_real_test.go`（遵循现有 `*_real_test.go` 的构建标签和 `scripts/real-core-packages.sh` 登记方式）

**Interfaces:**
- Consumes: Task 1 的 `ListedDirectOutbounds`、`OutboundListed`、`OutboundSourceList`。
- Produces: `func applyEgressList(doc *configDocument, state desiredstate.State, options RenderOptions) error`

> **2026-12-01 改为规则拼接（Owner 选定方案 1）**：loopback 方案作废。原因：v26.3.27 的 loopback 不支持再嗅探，而且二次 dispatch 会让 `user>>>` 流量统计翻倍。

渲染方式（作用于 `compileRouting` 产出的最终规则表）：
1. 对每个 `sourceID` 属于 `ListedDirectOutbounds()` 的 freedom 出站 `X`（含访问记录复制出来的副本），新增克隆 `X` + 绑定后缀：带 `sendThrough`=节点 IP、网卡、地址族策略（复用 `applyOutboundNetwork`）；设了服务器强制 IP 时加 `sockopt.mark = hostnet.ListEgressMark`。克隆保留 `sourceID`，原 `X` 不绑定。标签字符须符合访问日志解析器（`internal/agent/collector/xray_line.go` 的 `tag()`）以及 `~egress~` 克隆的现有做法。
2. 对目标为上述 `X` 的每条规则 `R`（含入站默认规则），在 `R` 之前插入：
   - 名单有域名类条目（域名、后缀、关键字、domain 行为的原生规则集）且 `R.Domain` 为空：插入 `R ∪ {domain: 名单域名}`；
   - 名单有 IP 类条目（CIDR、ipcidr 行为的规则集）且 `R.IP` 为空：插入 `R ∪ {ip: 名单 IP}`。
   - 插入规则的目标：`only_listed` 指向绑定克隆，`R` 保持原目标；`except_listed` 下插入规则指向原 `X`，`R` 改指绑定克隆。
   - 名单与 `R` 存在同类条件（名单有域名而 `R.Domain` 非空，或名单有 IP 而 `R.IP` 非空）时返回 `ErrEgressListXrayConflict`，消息中写明策略 ID。
3. 目标为 balancer 且成员（含 fallbackTag）里有上述 `X` 的规则：克隆该 balancer，把成员 `X` 替换为绑定克隆，再按第 2 步拼接；observatory 的 subjectSelector 同步加入新成员。
4. 入站出口 IP 克隆图（`~egress~k`）中的规则和出站不参与拼接（入站出口 IP 优先）。
5. 冲突检测抽成共享函数 `desiredstate.EgressListXrayConflict(state State) error`（`pkg/contracts/desiredstate/egress_list.go`），按策略的 Match（Domains/Suffixes/Keywords/domain 规则集，以及 CIDRs/ipcidr 规则集）判断：目标为 Direct 类出站、或为包含 Direct 成员的出口组的已启用策略。面板在 `RequireOutboundSourceSupport` 中、节点有启用的 Xray 核心且 `OutboundListed()` 时调用它，返回 `CapabilityError{Err: ErrEgressListXrayConflict("egress_list_xray_conflict")}`，消息为「Xray 核心上，按名单选择出口 IP 不能与按同类条件匹配的直连策略「<名称>」同时使用」。

- [ ] **Step 1: 写测试**
  - `TestEgressListOnlyListedRoutes`：默认规则之前插入了域名规则和 IP 规则，均指向绑定克隆（`sendThrough=192.0.2.5`）。
  - `TestEgressListExceptListedRoutes`
  - `TestEgressListConflictRejected`：直连策略带域名、名单也带域名时返回 `ErrEgressListXrayConflict`。
  - `TestEgressListBalancerClone`
  - `TestEgressListSkipsOutboundWithOwnSource`：自带 `SourceIP` 的 Direct 资源不被改写。
  - `TestEgressListMarkWhenHostForced`：设了服务器强制 IP 时，绑定克隆带 `mark`。
  - `TestEgressListProxyOutboundUnbound`：名单模式下，代理出站没有 `sendThrough`。
  - `TestEgressListAccessAttribution`：经绑定克隆出站的连接，访问记录归属原 Direct 出站。
  - `TestEgressListAllModeUnchanged`：全部模式的渲染结果与现有 golden 文件一致。
- [ ] **Step 2: 实现。**
- [ ] **Step 3: 本地 `go build ./...`、`go vet ./internal/agent/core/xray/`。**
- [ ] **Step 4: 提交** `feat(xray): route listed direct traffic through a bound clone`

### Task 7: sing-box——节点名单渲染

**Files:**
- Create: `internal/agent/core/singbox/egress_list.go`
- Modify: `internal/agent/core/singbox/render.go`（`compileRoutes` 之后调用）、`internal/agent/core/singbox/network.go`、`internal/agent/core/singbox/adapter.go:709`（`capabilities.EgressListSupported = true`）
- Test: `internal/agent/core/singbox/egress_list_test.go`

**Interfaces:**
- Consumes: 同 Task 6。
- Produces: `func applyEgressList(doc *document, state desiredstate.State, options renderOptions) error`

渲染方式：对每个被引用的 Direct 出站 `D`，新增 direct 出站 `D~list~bound`。它带 `inet4_bind_address`/`inet6_bind_address`、`bind_interface` 和地址族策略（复用 `sourceBind`）；设了服务器强制 IP 时再加 `routing_mark = hostnet.ListEgressMark`。原 `D` 不绑定。对每条目标为 `D` 的路由规则 `R`（`route.final` 视为匹配一切的 `R`）：
- `only_listed`：在 `R` 之前插入 `{type:"logical", mode:"and", rules:[R 的条件, 名单条件]} → D~list~bound`。名单条件内部的域名、IP、规则集之间是"或"的关系，作为 `logical` 的 `or` 子规则写入。
- `except_listed`：在 `R` 之前插入 `{logical and:[R, {logical or: 名单, invert:true}]} → D~list~bound`。
- 访问记录与统计按 `~list~bound` 后缀归属回 `D`，参照 `inbound_egress.go` 中 `~egress~` 的归属做法。
- 核心 DNS（`_panel_dns_`）与组探测不绑定（Task 1 的 `OutboundNetwork` 已保证）。

- [ ] **Step 1: 写测试**
  - `TestSingboxEgressListOnlyListed`：断言插入的 `logical` 规则 JSON，以及 bound 出站的 `inet4_bind_address`。
  - `TestSingboxEgressListExceptListedInvert`
  - `TestSingboxEgressListFinalDirect`：`final=direct` 时，名单规则追加在路由规则末尾。
  - `TestSingboxEgressListRoutingMark`
  - `TestSingboxEgressListDNSUnbound`
  - `TestSingboxEgressListAllModeUnchanged`（golden）
- [ ] **Step 2: 实现。**
- [ ] **Step 3: 本地 `go build ./...`、`go vet ./internal/agent/core/singbox/`。**
- [ ] **Step 4: 提交** `feat(sing-box): logical rules for listed direct traffic`

### Task 8: 前端——设置卡片与状态展示

**Files:**
- Modify: `web/src/modules/nodes/api.ts`（`NodeView`、保存请求体、`heartbeat.host_list_status` 类型）
- Modify: `web/src/modules/nodes/components/detail/ServerSettings.vue:320-420`（出站网络卡片）
- Modify: `web/src/modules/nodes/components/detail/ServerOverview.vue`、`web/src/modules/nodes/sourceAddress.ts`（显示等待解析和解析失败）
- Modify: `web/src/components/ConfigDiffViewer.vue`（新字段的中文标签）
- Test: 无新增前端测试（项目现有约定以类型检查为门禁）；若 Owner 同意新增测试，在 `web/src/modules/nodes/` 现有测试文件旁补充 `sourceAddress` 的状态文案用例。

界面（遵循 `docs/design-system.md` 和现有卡片样式）：
- 「核心出站源 IP」下方显示「使用方式」单选（三条固定文案），只在 IP 非空时出现。选名单模式后出现：
  - 名单文本框：每行一条，`suffix:` 前缀表示后缀，`keyword:` 前缀表示关键字，能解析为 IP/CIDR 的按 IP 处理，其余按精确域名处理；
  - 规则集多选，数据来自现有规则集列表接口。
- 「服务器强制出站 IPv4/IPv6」下方同样显示「使用方式」，名单只接受域名和 IP/CIDR，下方附固定提示文案。
- 填写的 IP 与节点上报的公网 IP（`publicIp`，取自默认路由网卡）相同时，在字段下方显示提示「这个 IP 就是服务器默认使用的地址，名单外的流量也会用它」，不阻止保存。
- 保存失败时显示后端返回的中文消息。
- 概览页：`host_list_status.pending` 非空时显示「服务器名单：N 个域名等待解析」，`failed` 非空时显示「N 个域名解析失败」，悬停列出域名。

- [ ] **Step 1: 实现上述界面与类型。**
- [ ] **Step 2: 本地 `npm --prefix web run type-check`**，预期 0 错误。
- [ ] **Step 3: 提交** `feat(web): egress list modes in server settings`

### Task 9: 文档

**Files:**
- Modify: `docs/project-spec.md`：第 13.1 节（新增「按名单选择出口 IP」条目，说明两种名单、优先级、交界规则 A、已知限制）、第 26 节表结构、迁移表（约 577 行处追加 0169）、心跳字段列表（约 884 行处追加 `host_list_status`（40））、第 27 节 API（节点设置字段、`service-sets/{id}/references` 新增 `nodes`）
- Modify: `docs/operations.md`：强制出站章节补充名单模式排错（`host-list-cache.json`、等待解析、标记豁免）
- Modify: `docs/protocol-support-matrix.md`：GOST 不支持节点名单
- Modify: `docs/superpowers/specs/2026-11-30-egress-ip-lists-design.md`：状态改为「已批准，实施中」

- [ ] **Step 1: 按上面列表修改文档。**
- [ ] **Step 2: 提交** `docs: egress list modes`

### 收尾：统一检查

- [ ] 推送 `feat/egress-ip-lists` 分支（需 Owner 同意推送），触发 GitHub 检查，包括真实核心测试的 job。
- [ ] 失败的包重跑一次；仍失败就先判断是代码问题还是测试问题，再修代码。
- [ ] 检查通过后，向 Owner 汇报。是否进入发版流程（`docs/release-runbook.md`）由 Owner 决定。
