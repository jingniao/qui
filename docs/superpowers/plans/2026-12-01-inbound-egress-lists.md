# 节点出口名单与出口名单规则集实施计划

> **执行方式**　Owner 已选当前执行者自行实施。进入实施时用 `superpowers:executing-plans`，从下方接手记录继续。

**Goal:** 节点（入站）的「出口 IP」增加 所有流量 / 只有名单里的 / 除了名单里的 三种模式和各自的名单；规则集按用途分为分流和出口名单，三种出口名单只能引用出口名单规则集；Xray 冲突提示写明具体内容。

**Architecture:** 面板在 `inbounds` 表保存模式与名单，发布时经 `NetworkResolver` 把规则集展开进 `desiredstate.Inbound`。Agent 侧，名单模式的节点不再进入「所有流量」那套 `~egress~` 克隆，而是在核心出站名单拼接之前，对落到 Direct 的规则逐条插入带 `inboundTag`/`inbound` 与名单条件的变体，目标为绑定节点 IP 的克隆出站（Xray 规则拼接，sing-box `logical` 规则）。冲突检测集中在 `desiredstate`，面板发布前和 Agent 渲染时共用；中文提示由 `policy.Service` 根据存储的名单与策略拼出。

**Tech Stack:** Go（面板、Agent）、SQLite 迁移、protobuf、Xray-core、sing-box、Vue 3 + TypeScript。

**Spec:** `docs/superpowers/specs/2026-12-01-inbound-egress-lists-design.md`

## 接手记录

会话 879 已确认采用规则集按用途划分、Xray 规则拼接两项设计。Owner 随后明确同意补测试、在发布差异里补上原有的「出口 IP」，并要求自行完成。

| 任务 | 工作区证据 | 继续位置 |
| --- | --- | --- |
| 1. 契约 | `10f0c22` | 已有实现与测试源码，纳入最终 CI。 |
| 2. 规则集用途和迁移 | `5ec6de3` | 已有实现与测试源码，纳入最终 CI。 |
| 3. 服务器两份名单 | `7854518` | 已有实现与测试源码，纳入最终 CI。 |
| 4. 节点存储、草稿与快照 | `930c33e` | 已有实现与测试源码，纳入最终 CI。 |
| 5. 面板门控与冲突提示 | `88ceeeb` | 已有实现与测试源码，纳入最终 CI。 |
| 6. Agent 公共部分和 Xray | 工作区已包含能力上报、规则拼接、宿主机标记、原生规则集生命周期及回归用例。 | 纳入最终 CI，包括真实核心。 |
| 7–9. sing-box、前端和文档 | 工作区已包含 sing-box 渲染、三处名单界面、发布差异、产品文档及回归用例。 | 纳入最终 CI，另核对界面流程。 |

接手依据为当前分支 `feat/inbound-egress-lists` 和上述提交。Task 1–5 的原步骤保留作验收索引，后文列出的历史路径和测试名以分支中的实际实现为准。提交或测试源码的存在只用于记录实现进度。

实现复核补齐了 Xray 按入站凭据筛选冲突及按冲突类别列出规则集、订阅模板用途错误码和服务器名单对通配符域名的限制。两种真实核心用例让默认路由与名单路由使用不同源地址，以便检测名单被忽略的情况。

## Global Constraints

- 模式取值：期望状态与 API 只用 `""`、`only_listed`、`except_listed`；数据库默认 `'all'`，读出时映射为 `""`（沿用 `internal/panel/node` 的 `egressModeToDB` / `validEgressMode`）。
- 「所有流量」模式下，`desiredstate.State` 序列化字节、Xray/sing-box 渲染结果与改动前完全相同。
- 规则集用途取值：`routing`、`egress_list`；数据库列默认 `'routing'`。错误码：`service_set_purpose_mismatch`、`service_set_host_list_incompatible`。
- 能力与错误码：`CoreCapability.inbound_egress_list_supported = 19`、`Capabilities.inbound_egress_list_supported = 37`；`inbound_egress_list_unsupported`、`inbound_egress_list_unsupported_core`（GOST）；冲突仍为 `egress_list_xray_conflict`。
- 上限：节点名单手写不超过 2000 条（`desiredstate.MaxPolicyMatchers`），展开后不超过 50000 条，最多引用 32 个规则集（`maxEgressListServiceIDs`）；服务器出站名单含展开后总数不超过 1000 条（`MaxHostListEntries`），域名不超过 256 个（`MaxHostListDomains`）。
- 克隆标签：出站 `<原标签>~inlist~<k>`，负载均衡器 `<原标签>~inlist~<k>`，均衡器成员 `_access_inlist_selector~<k>_<原标签>`；`k` 是名单模式且启用的节点按 ID 排序后的序号，从 0 开始。
- 界面文案固定：「所有流量都用这个 IP」「只有名单里的用这个 IP」「除了名单里的，都用这个 IP」（复用 `egressListModel.ts` 的 `EGRESS_MODE_OPTIONS`）；切换器文案「分流规则集」「出口名单规则集」；服务器名单规则集提示「只显示仅含精确域名和 IP 的出口名单规则集」。
- 迁移编号 0170，文件 `migrations/0170_inbound_egress_lists.sql`，同时在 `migrations/checksums_test.go` 登记校验和。
- 最低兼容 v1.7.5，保留该版本接受的有效数据和在途任务。v1.14.0（迁移头 0169）的核心出站名单升级后须保持内容与命中结果。
- Owner 已授权为本功能新增测试。测试只走 GitHub Actions，本地和 192.168.5.36 均不运行测试任务。本地非测试检查按收尾清单执行一轮。
- 继续使用 `feat/inbound-egress-lists`，起点 `44c92f0`。各任务的提交文案供获得对应授权后使用。暂存、提交、推送、打 tag 和发版以 Owner 的明确授权为准。

## Review Focus

1. **「所有流量」模式的节点升级后渲染有任何变化**：期望 Xray、sing-box 渲染结果逐字节相同。测试放在 Task 6、Task 7。
2. **v1.14.0 的核心出站名单引用了分流规则集，升级到 0170**：期望自动生成出口名单副本、引用改指向副本，发布展开的条目与升级前一致。测试放在 Task 2。
3. **节点选"除了名单里的"，服务器核心出站名单也是名单模式，两边都写了域名，节点在 Xray 上**：期望发布被拒绝，提示同时写出两份名单的条目。测试放在 Task 1、Task 5、Task 6。
4. **服务器出站名单引用的出口名单规则集，被编辑成含 `suffix:` 条目**：期望保存规则集被拒绝，提示写明是哪台服务器在引用。测试放在 Task 3。
5. **编辑器里把名单模式节点的出口 IP 改回"跟随服务器设置"**：期望保存后模式变为 `all`、名单为 `{}`，发布后节点状态不会一直停在"有修改"。测试放在 Task 4。
6. **原生规则集只被一个节点名单引用**：所属核心首次应用前须取得文件，清理时保留当前及可回退修订仍引用的文件。Task 6。
7. **同一出站组同时有 Direct 和代理成员，且可能走备用目标**：选中的 Direct 用节点出口 IP，代理或服务器出站仍走原绑定，保留成员顺序和访问归属。Task 6、Task 7。
8. **sing-box 没有命中更高优先级的策略**：每个节点的终结规则也要应用名单。名单外回到该节点的原默认目标和服务器设置。Task 7。
9. **发布差异只改出口 IP，或将 IP 和名单一起清空**：三个公开字段逐项显示变化，与编辑器文案一致。Task 8。

---

### Task 1: 契约——节点名单字段、校验、冲突检测、协议能力

**Files:**
- Modify: `pkg/contracts/desiredstate/state.go`（`Inbound` 结构、`State.Validate` 中节点循环）
- Modify: `pkg/contracts/desiredstate/egress_list.go`（冲突检测泛化）
- Modify: `pkg/contracts/desiredstate/host_exemptions.go`
- Modify: `proto/agent.proto`，运行 `scripts/generate-proto.sh` 重新生成 `pkg/contracts/agentpb`
- Test: `pkg/contracts/desiredstate/inbound_egress_list_test.go`

**Interfaces:**
- Produces（desiredstate）:
  ```go
  // Inbound 新增（紧跟 EgressSourceIP）：
  EgressSourceMode string      `json:"egress_source_mode,omitempty"`
  EgressSourceList *EgressList `json:"egress_source_list,omitempty"`
  func (in Inbound) EgressListed() bool // in.EgressSourceMode != ""
  // 节点名单要克隆的 Direct 出站：Enabled && Protocol=="direct" && !UseHostNetwork，
  // 包括自带 SourceIP/SourceInterface 的（设计 5.2），按 Outbounds 原顺序。
  func (s State) InboundListedDirectOutbounds() []string

  type EgressListConflict struct {
      InboundID string // "" 表示服务器的核心出站名单
      PolicyID  string // "" 表示冲突对象是服务器的核心出站名单
      Class     string // "domain" 或 "ip"
  }
  // 原 PolicyID/PolicyName 字段删除，改为携带全部冲突；Unwrap 仍返回 ErrEgressListXrayConflict。
  type EgressListXrayConflictError struct{ Conflicts []EgressListConflict }
  // nodeList：是否检查核心出站名单（节点有启用的 Xray 核心时为 true）；
  // xrayInbounds：由 Xray 渲染的名单模式节点 ID。无冲突返回 nil。
  func EgressListXrayConflicts(state State, nodeList bool, xrayInbounds map[string]bool) error
  ```
  原 `EgressListXrayConflict(state)` 删除，调用方改用新函数。
- Produces（proto）：`CoreCapability.inbound_egress_list_supported = 19`；`Capabilities.inbound_egress_list_supported = 37`。

规则：
- `State.Validate`：模式只能取三种值；模式非空时 `EgressSourceIP` 必须非空、`EgressSourceList` 非 nil 且 `!Empty()`（desiredstate 不引用 policy 包，条目规范化由面板保存时和渲染器里的 `policy.ValidateEgressList(list, false)` 负责）；模式为空时名单必须为 nil；`Core == CoreGost` 且模式非空时返回 `inbound_egress_list_unsupported_core`。
- 冲突判定（三类，两两比较条件类别，类别由现有 `egressListConditionClasses` / `matchConditionClasses` 得出）：
  1. `nodeList && Network.OutboundListed()`：沿用现有可达性逻辑（目标为 `ListedDirectOutbounds`）。
  2. 对每个 `xrayInbounds` 中的启用节点：作用于本节点的启用策略中，目标可达 `InboundListedDirectOutbounds()` 且与节点名单同类别的，记 `{InboundID, PolicyID, Class}`。
  3. 节点为 `except_listed` 且 `nodeList && Network.OutboundListed()`：节点名单与核心出站名单同类别时，记 `{InboundID, "", Class}`。
  可达性函数抽成 `policyReaches(p Policy, targets map[string]bool) bool` 供 1、2 共用。同一对象两种类别都冲突时记两条。结果按 `InboundID`、`PolicyID`、`Class` 排序。
- `ExtraHostExemptions`：名单模式的节点不再按地址加入豁免（由连接标记放行）；同一地址被「所有流量」模式的节点使用时照旧加入。

- [ ] **Step 1: 写测试。**
  - `TestInboundAllModeKeepsBytes`：`Inbound{EgressSourceIP:"192.0.2.7", ...}` 序列化后不含 `egress_source_mode`、`egress_source_list`。
  - `TestInboundEgressListValidate`：模式已设但 IP 为空、名单为空、模式为空却带名单、模式非法、GOST 带模式，五种情况都报错；GOST 那种错误文本为 `inbound_egress_list_unsupported_core`。
  - `TestInboundListedDirectOutboundsIncludesBound`：带 `SourceIP` 的 Direct 入选；`UseHostNetwork` 的、已禁用的、非 direct 的排除。
  - `TestEgressListXrayConflictsInboundPolicy`：节点名单含 `netflix.com`，一条启用直连策略含 `Domains:["a.com"]` → 返回 `{InboundID:"in1", PolicyID:"p1", Class:"domain"}`；把节点改为不在 `xrayInbounds` → nil。
  - `TestEgressListXrayConflictsExceptWithNodeList`：节点 `except_listed` 名单含 `suffix:openai.com`，核心出站名单 `only_listed` 含 `netflix.com` → `{InboundID:"in1", PolicyID:"", Class:"domain"}`；节点改为 `only_listed` → nil；核心出站名单只含 `1.1.1.1/32` → nil。
  - `TestEgressListXrayConflictsReportsAll`：两条策略都冲突时返回两条，顺序按 PolicyID。
  - `TestExtraHostExemptionsListedInbound`：强制出站已设，名单模式节点 IP 不在豁免中；再加一个同 IP 的「所有流量」节点后出现。
- [ ] **Step 2: 实现上述签名，改 proto 并重新生成；更新 `EgressListXrayConflict` 的现有调用方**（`internal/panel/node/outbound_source_gate.go`、`internal/agent/core/xray/egress_list.go`），冲突消息暂时用 `err.Error()`，Task 5 再换成中文提示。
- [ ] **Step 3: `go build ./...`、`go vet ./pkg/contracts/...`**，预期无输出。
- [ ] **Step 4: 提交** `feat(contracts): per-inbound egress list fields and conflict detection`

---

### Task 2: 规则集用途——迁移、存储、引用、各引用方的用途约束

**Files:**
- Create: `migrations/0170_inbound_egress_lists.sql`；Modify: `migrations/checksums_test.go`
- Modify: `internal/panel/policy/repository.go`（`ServiceSet`、`ServiceInput`、读写 SQL、列表过滤、`serviceReferences`、`ServiceReferences`、`DeleteService`）
- Modify: `internal/panel/policy/handler_http.go`（列表接口读 `?purpose=`）
- Modify: `internal/panel/policy/external_sources.go:299`（`referencedByEnabledPolicy` 加入节点名单与服务器出站名单）
- Modify: `internal/panel/policy/service.go`（节点策略保存时检查用途）
- Modify: `internal/platform/server/subscription_rules.go`（`ServiceSetExists` 与 `ServiceRule` 只认 `routing`）
- Test: `internal/panel/policy/service_set_purpose_test.go`、`internal/platform/server/subscription_rules_purpose_test.go`、`migrations/inbound_egress_lists_test.go`

**Interfaces:**
- Produces:
  ```go
  // node 包
  const (ServicePurposeRouting = "routing"; ServicePurposeEgressList = "egress_list")
  // ServiceSet、ServiceInput 新增：
  Purpose string `json:"purpose"`
  // ServiceReferences 新增：
  HostLists []NodeReference         `json:"hostLists"`
  Inbounds  []InboundReference      `json:"inbounds"`
  type InboundReference struct{ ID, Name, NodeID, NodeName string } // json: id,name,nodeId,nodeName
  var ErrServicePurposeMismatch = errors.New("service_set_purpose_mismatch")
  func (r *Repository) Services(ctx context.Context, purpose string, page, size int) ([]ServiceSet, int, error) // "" 表示不过滤
  ```

迁移 0170 内容：
1. `ALTER TABLE inbounds ADD COLUMN egress_source_mode TEXT NOT NULL DEFAULT 'all' CHECK(egress_source_mode IN ('all','only_listed','except_listed'));`
2. `ALTER TABLE inbounds ADD COLUMN egress_source_list_json TEXT NOT NULL DEFAULT '{}';`
3. `ALTER TABLE service_sets ADD COLUMN purpose TEXT NOT NULL DEFAULT 'routing' CHECK(purpose IN ('routing','egress_list'));`
4. 复制 `nodes.outbound_source_list_json.serviceIds` 引用的每个规则集（不论模式）：临时映射表 `(old_id, new_id = lower(hex(randomblob(16))))`；插入 `service_sets` 副本（`purpose='egress_list'`、`builtin=0`、`folder_id` 照抄；名称为原名加 `（出口名单）`，该名称已存在时改为原名加 `（出口名单 <new_id 前 6 位>）`）；照抄 `service_set_entries`（新自增 ID）和 `service_set_sources` 全部列（新 ID 同样用 `randomblob`，`encrypted_cache` 原样复制，`Vault.Open` 不绑定行 ID）；用 `json_set(outbound_source_list_json,'$.serviceIds',(SELECT json_group_array(coalesce(m.new_id,j.value)) FROM json_each(...) j LEFT JOIN map m ON m.old_id=j.value))` 改写引用，保持原顺序；删除临时表。

规则：
- 界面创建规则集时传入当前用途（`routing` / `egress_list`），内置规则集为 `routing`。API 省略用途时，创建沿用 `routing`，更新保留原值。
- 更新时 `Purpose` 改变：内置规则集拒绝；`serviceReferences` 任一项非空时返回 409 `ServiceReferencedError`。
- `serviceReferences` 新增：`nodes.host_source_list_json.serviceIds` → `HostLists`；`inbounds.egress_source_list_json.serviceIds`（联表取节点名和服务器名）→ `Inbounds`。删除和改用途都检查全部五类引用。
- 用途约束：节点策略 `Match.ServiceIDs`、客户端策略 RULE-SET（`ServiceSetExists`）只接受 `routing`；`/sub/{token}/rules/{id}` 对 `egress_list` 返回 404。不符时错误码 `service_set_purpose_mismatch`，消息「规则集「<名称>」是出口名单规则集，不能用于分流」或「规则集「<名称>」是分流规则集，不能用于出口名单」。
- `referencedByEnabledPolicy` 增加：名单模式的未删除节点在 `inbounds.egress_source_list_json` 中引用，以及 `nodes.host_source_mode<>'all'` 时 `host_source_list_json` 中引用。

- [ ] **Step 1: 写测试。**
  - `TestMigration0170CopiesReferencedServiceSets`：在 0169 状态下建一个分流规则集「流媒体」（2 条 entries、1 个 yaml source 带缓存），节点核心出站名单引用它；迁移后存在 `purpose='egress_list'` 的「流媒体（出口名单）」，entries 和 source（含 `encrypted_cache`）一致，节点的 `serviceIds` 指向新 ID，原规则集仍为 `routing` 且内容不变。
  - `TestMigration0170NameCollision`：已存在名为「流媒体（出口名单）」的规则集时，副本名为「流媒体（出口名单 xxxxxx）」。
  - `TestServicePurposeChangeBlockedWhenReferenced`：被节点名单引用的出口名单规则集改为 `routing` 返回 `ServiceReferencedError`，`References.Inbounds` 含该节点。
  - `TestPolicyRejectsEgressListServiceSet`：节点策略引用出口名单规则集返回 `ErrServicePurposeMismatch`。
  - `TestRuleProviderHidesEgressListSet`：`ServiceRule` 对出口名单规则集返回 `ErrServiceRuleNotFound`。
- [ ] **Step 2: 写迁移、登记校验和，实现上述签名与规则。**
- [ ] **Step 3: `go build ./...`、`go vet ./internal/panel/policy/... ./internal/platform/server/... ./migrations/...`**，预期无输出。
- [ ] **Step 4: 提交** `feat(policy): rule set purpose for routing and egress lists`

---

### Task 3: 服务器的两份名单改用出口名单规则集

**Files:**
- Modify: `internal/panel/node/settings.go`（`validateEnabledServiceSetsTx` 换为新函数；服务器出站名单允许 `ServiceIDs`）
- Modify: `internal/panel/policy/service.go`（`ResolveNetwork` 展开服务器出站名单）
- Modify: `internal/panel/proxy/service.go:41`（`ResolveNodeNetwork` 的快捷判断加上服务器出站名单）
- Modify: `internal/panel/policy/repository.go`、`internal/panel/policy/service_purpose.go`（`SaveService` 检查服务器出站名单兼容性）
- Test: `internal/panel/node/egress_service_sets_test.go`、`internal/panel/policy/service_set_purpose_test.go`

**Interfaces:**
- Consumes: Task 2 的 `purpose` 列与错误码。
- Produces（node 包，供 Task 4 复用）:
  ```go
  // 检查规则集存在、启用、purpose='egress_list'；host 为 true 时还要求没有 suffix/keyword 条目、没有外部来源。
  func ValidateEgressServiceSetsTx(ctx context.Context, tx *sql.Tx, ids []string, host bool) error
  // 规范化并校验节点或核心出站名单（手写不超过 2000 条、ValidateEgressList(false)、规则集去重且不超过 32 个、手写和规则集不能都为空）。
  // label 用于错误消息，如 "核心出站名单"、"节点出口名单"。
  func NormalizeEgressList(list StoredEgressList, label string) (StoredEgressList, error)
  ```

规则：
- 核心出站名单：保存时 `ValidateEgressServiceSetsTx(ids, false)`；`settings.go` 中原有的规范化逻辑改为调用 `NormalizeEgressList`。
- 服务器出站名单：允许 `ServiceIDs`；`ValidateEgressServiceSetsTx(ids, true)`；在同一事务内统计引用规则集的 `domain`/`cidr` 条目数，加上手写条目后仍受 1000/256 上限约束，超限时提示「服务器出站名单（含规则集）不能超过 1000 条」或「……域名不能超过 256 个」。手写和规则集都为空时拒绝。
- `ResolveNetwork`：`HostListed()` 且有 `ServiceIDs` 时，用 `expandServiceSet(ctx, id, false, list)` 展开进 `HostSourceList`，再用 `ValidateEgressList(list, true)` 校验。
- `SaveService`：目标规则集为 `egress_list`、被服务器出站名单引用，且保存后会含 suffix/keyword 条目或外部来源时，返回 `service_set_host_list_incompatible`，消息「服务器「<名称>」的出站名单引用了这个规则集，服务器出站名单只支持精确域名和 IP」。

- [ ] **Step 1: 写测试。**
  - `TestHostListAcceptsExactEgressServiceSet`：引用只含 `domain`/`cidr` 的出口名单规则集，保存成功；`ResolveNetwork` 结果的 `HostSourceList.Domains` 含规则集条目。
  - `TestHostListRejectsSuffixServiceSet`：规则集含一条 suffix 时保存失败。
  - `TestHostListCountsExpandedEntries`：手写 990 条加上规则集 11 条，保存失败。
  - `TestCoreListRejectsRoutingServiceSet`：核心出站名单引用分流规则集，返回 `service_set_purpose_mismatch`。
  - `TestSaveServiceRejectsHostListIncompatible`：被服务器出站名单引用的规则集加一条 suffix，返回 `service_set_host_list_incompatible`，消息含服务器名。
- [ ] **Step 2: 实现。**
- [ ] **Step 3: `go build ./...`、`go vet ./internal/panel/node/... ./internal/panel/policy/... ./internal/panel/proxy/...`**，预期无输出。
- [ ] **Step 4: 提交** `feat(node): server egress lists reference egress rule sets`

---

### Task 4: 面板——节点名单的存储、接口、草稿与快照

**Files:**
- Modify: `internal/panel/proxy/model.go`（`Inbound`、`InboundInput` 及校验）
- Modify: `internal/panel/proxy/repository.go`（读写 SQL：第 100、281–345 行附近）
- Modify: `internal/panel/proxy/service.go`（`SaveInbound` 校验与能力检查，第 156 行附近）
- Modify: `internal/panel/proxy/inbound_projection.go`、`internal/panel/proxy/snapshot.go:316`（两处都通过同一个 helper 产出名单）
- Modify: `internal/panel/proxy/service.go`（`NetworkResolver` 新增方法）、`internal/panel/policy/service_purpose.go`（实现）、`internal/panel/proxy/inbound_egress_list.go`（快照和草稿共用）
- Modify: `internal/panel/system/backup/outbound_source.go`（`validateInboundEgress`）
- Test: `internal/panel/proxy/inbound_egress_list_test.go`、`internal/panel/deployment/inbound_state_test.go`、`internal/panel/policy/service_set_purpose_test.go`

**Interfaces:**
- Consumes: Task 1 的 `Inbound.EgressSourceMode/List`；Task 3 的 `node.NormalizeEgressList`、`node.ValidateEgressServiceSetsTx`。
- Produces:
  ```go
  // proxy.Inbound 新增：
  EgressSourceMode string                `json:"egressSourceMode"`
  EgressSourceList node.StoredEgressList `json:"egressSourceList"`
  // proxy.InboundInput 新增（nil 表示保持原值）：
  EgressSourceMode *string                `json:"egressSourceMode,omitempty"`
  EgressSourceList *node.StoredEgressList `json:"egressSourceList,omitempty"`
  // NetworkResolver 新增：
  ResolveInboundEgressList(ctx context.Context, n node.Node, list node.StoredEgressList) (*desiredstate.EgressList, error)
  // proxy 包内部 helper，snapshot 与 InboundDraft 共用：
  func (s *Service) inboundEgress(ctx context.Context, n node.Node, record Inbound) (string, *desiredstate.EgressList, error)
  ```

规则：
- 保存：`EgressSourceIP` 为空时，强制 `mode=all`、`list={}`，不论输入是什么。模式非空时，在保存事务内调用 `NormalizeEgressList(list, "节点出口名单")` 和 `ValidateEgressServiceSetsTx(ids, false)`。
- 保存成功后，名单模式且引用了规则集时，触发规则集刷新（与 `internal/panel/node/handler_http.go:281` 的 `OnEgressServiceSets` 相同的接线方式）。
- 能力检查：在 `service.go:157` 的 `RequireOutboundSourceSupport` 调用里，把模式和一个非空的占位名单一并传入（只检查能力，不检查冲突）。
- `ResolveInboundEgressList`：手写条目加上规则集展开（`native := s.nodeNative(ctx, n.ID)`），展开后为空时返回 `ErrEgressListEmpty`，再执行 `ValidateEgressList(list, false)`。
- `inboundEgress`：模式为 `all` 时返回 `("", nil, nil)`；否则返回 `(mode, 展开结果, err)`。展开出错时，按现有格式在错误前加上「入站「<名称>」（<ID>）：」。
- 备份校验：0170 已应用时，模式取值合法、JSON 能解码；模式非 `all` 时 IP 必须非空，否则 `ErrArchive`。验收普通入站的模式、条目和引用随备份还原。服务器出站专用监听由面板托管，继续沿用现有恢复路径。
- `deployment/user_access.go:136`、`canvas_publish_apply.go:132` 不传新字段（nil 即保持原值），不需要改。

- [ ] **Step 1: 写测试。**
  - `TestSaveInboundClearingEgressIPResetsList`：已有 `only_listed` 名单的节点，以 `egressSourceIp:""` 保存后，读出 `EgressSourceMode==""`、`EgressSourceList` 各字段为空数组。
  - `TestSaveInboundOmittedListKeepsValue`：只改名称（新字段为 nil）时，名单保持不变。
  - `TestInboundStatesListedInboundEffective`：名单模式节点发布后，`InboundStates` 返回生效状态。
  - `TestSaveInboundRejectsRoutingServiceSet`：引用分流规则集返回 `service_set_purpose_mismatch`。
  - `TestSnapshotExpandsInboundList`：引用含 2 个域名的出口名单规则集，快照里 `Inbound.EgressSourceList.Domains` 含手写条目和这 2 个域名。
- [ ] **Step 2: 实现。**
- [ ] **Step 3: `go build ./...`、`go vet ./internal/panel/proxy/... ./internal/panel/policy/... ./internal/panel/system/backup/...`**，预期无输出。
- [ ] **Step 4: 提交** `feat(proxy): store and publish per-inbound egress lists`

---

### Task 5: 面板——能力门控与冲突提示

**Files:**
- Modify: `internal/panel/node/outbound_source_gate.go`（新错误码、节点名单能力、冲突检测）
- Modify: `internal/panel/proxy/service.go:33`（`NetworkResolver` 新增方法）、`internal/panel/policy/egress_conflict.go`（新建，实现中文提示）
- Modify: 冲突的五个调用点：`internal/panel/proxy/snapshot.go:253`、`internal/panel/proxy/service.go:389`、`internal/panel/proxy/server_egress.go:489`、`internal/panel/deployment/baseline.go:65`、`internal/panel/deployment/multi_core.go:75`
- Modify: `internal/panel/node/multi_core.go`（单核心能力透传）、`internal/panel/node/egress_conflict.go` 和 `internal/panel/deployment/egress_conflict.go`（冲突消息组装及接线）
- Test: `internal/panel/node/inbound_egress_list_gate_test.go`、`internal/panel/policy/service_set_purpose_test.go`

**Interfaces:**
- Consumes: Task 1 的 `EgressListXrayConflicts`、`EgressListXrayConflictError`。
- Produces:
  ```go
  var ErrInboundEgressListUnsupported     = errors.New("inbound_egress_list_unsupported")
  var ErrInboundEgressListUnsupportedCore = errors.New("inbound_egress_list_unsupported_core")
  // NetworkResolver 新增：把冲突转成带中文消息的 *node.CapabilityError（Err = ErrEgressListXrayConflict）。
  DescribeEgressConflict(ctx context.Context, nodeID string, conflict *desiredstate.EgressListXrayConflictError) error
  // proxy 包：err 为冲突时调用 resolver 描述，否则原样返回。五个调用点统一用它。
  func DescribeGateError(ctx context.Context, resolver NetworkResolver, nodeID string, err error) error
  ```

规则：
- `RequireOutboundSourceSupport`：对每个 `EgressListed()` 的节点，核心为 GOST 时返回 `ErrInboundEgressListUnsupportedCore`（「GOST 入站不支持出口名单」）；`SelectedCore` 未上报 `InboundEgressListSupported` 时返回 `ErrInboundEgressListUnsupported`（「该入站核心不支持出口名单，请升级 Agent」）；服务器设置了强制出站 IP 而 `!c.GetHostSourceListSupported()` 时返回 `ErrHostSourceListUnsupported`（沿用现有消息）。
- 冲突检测：`nodeList = hasEnabledCore(c, xray)`；`xrayInbounds` 取名单模式且 `SelectedCore(c, in.Core).Name == xray` 的节点。有冲突时直接返回 `*EgressListXrayConflictError`，不再包装成 `CapabilityError`。
- `DescribeEgressConflict` 的消息格式（每条冲突一段，段与段之间空一行）：
  ```
  无法发布：<位置>与<对象>冲突。
  两者都按<域名|IP>匹配，Xray 无法同时满足。
  <位置简称>：<条目>
  <对象简称>：<条目>
  ```
  - 位置：「服务器「S」的核心出站名单」或「服务器「S」上节点「N」的出口名单（<模式文案>）」；位置简称为「核心出站名单」或「节点名单」。
  - 对象：「分流策略「P」」或「该服务器的核心出站名单」；对象简称为「策略」或「核心出站名单」。
  - 条目：从存储的名单或策略中取该类别的手写条目（域名类：`域名`、`suffix:x`、`keyword:x`；IP 类：CIDR），再加上全部引用规则集「规则集「名称」」；最多列 5 条，超出部分写「等 N 条」，分隔符为「、」。
  - 末尾追加一行：「请改为另一类条件、调整策略，或把该节点换到 sing-box 核心。」
- 节点名称和策略名称由 `policy.Service` 用自己的 SQL 读取。

- [ ] **Step 1: 写测试。**
  - `TestGateRejectsInboundListOnOldAgent`：Xray 核心未上报 `InboundEgressListSupported` 时返回 `ErrInboundEgressListUnsupported`。
  - `TestGateRejectsInboundListOnGost`：返回 `ErrInboundEgressListUnsupportedCore`。
  - `TestGateSkipsSingBoxInboundConflict`：节点由 sing-box 渲染时，即使有同类条件也返回 nil。
  - `TestDescribeEgressConflictInboundVsNodeList`：期望消息与设计 5.6 第二个示例逐行相同（服务器「HK」、节点「HK-01」、节点名单 `suffix:openai.com`、核心出站名单 `netflix.com` 加规则集「流媒体」）。
  - `TestDescribeEgressConflictTruncates`：7 条域名时只列 5 条，后接「等 2 条」。
- [ ] **Step 2: 实现，并把五个调用点改用 `DescribeGateError`。**
- [ ] **Step 3: `go build ./...`、`go vet ./internal/panel/...`**，预期无输出。
- [ ] **Step 4: 提交** `feat(panel): gate and explain per-inbound egress list conflicts`

---

### Task 6: Agent 公共部分与 Xray 渲染

**Files:**
- 核对工作区中的 `internal/agent/core/egress_sources.go`、`internal/agent/core/xray/{egress_list,inbound_egress,inbound_egress_list,render,detect}.go`、`internal/agent/core/multi.go`、`internal/agent/control/tuning.go`。
- Modify: `internal/agent/reconcile/hostnetwork.go`（宿主机标记）、`internal/agent/rulesets/rulesets.go`（原生规则集依赖）。
- 核对 `internal/agent/collector/xray_line.go` 的 `routeTag`。现有解析器已允许 `~`，沿用原规则，用用例验证标签与归属。
- Test: `internal/agent/reconcile/hostnetwork_test.go`、`internal/agent/rulesets/rulesets_test.go`、`internal/agent/core/xray/inbound_egress_list_test.go`、`internal/agent/core/xray/source_integration_test.go`。真实核心测试沿用现有 `XRAY_BINARY` 约定，`scripts/real-core-packages.sh` 已自动发现该包。

**Interfaces:**
- Consumes: Task 1 的字段、`InboundListedDirectOutbounds`、`EgressListXrayConflicts`。
- 沿用工作区中的 Xray 接口：
  ```go
  func applyInboundEgressList(doc *configDocument, state desiredstate.State) error
  func newEgressBinder(doc *configDocument, targets map[string]bool, configure func(*outboundConfig) error, mark bool, outTag func(tag string, selector bool) string, balancerSuffix string) (*egressBinder, error)
  func (b *egressBinder) boundTarget(r route) (target, bool, error)
  func (b *egressBinder) finish()
  ```
- `func Needs(coreName string, state desiredstate.State) []Need` 保持签名，供两个核心的 `PrepareRuleSets` 和 `CleanupRuleSets` 共用。

规则：
- `InboundEgressSources` 和旧克隆按 IP 收集节点的内层循环都只收「所有流量」模式。两个节点共用一个出口 IP 时，名单模式节点仍走自己的规则。
- reconcile：`network.OutboundListed() || 有启用的名单模式节点`，且设置了强制出站 IP 时，检查 `requireHostListFeature` 和 `CheckForcedEgressMark`，并设置 `desired.ListEgressMark = true`。核心出站名单启用时照旧清空 `ExemptIPv4/6`；`ExtraHostExemptions` 保留同 IP 的「所有流量」节点所需豁免。缺 helper 能力时保留上次成功配置并报错。
- `Needs` 在现有分流策略和核心出站名单之后，遍历传入核心状态中的启用节点，收集名单模式的 `EgressSourceList.RuleSets`，复用现有按 URL 去重和最短刷新间隔的逻辑。多核心沿用 `State.ForCore` 分片，历史修订沿用现有保留和回滚路径。
- 调用顺序：`applyInboundEgress` → `applyInboundEgressList` → `applyOutboundSource` → `applyEgressList`。`applyInboundEgressList` 开头调用 `EgressListXrayConflicts(state, true, 本核心渲染的名单模式节点)`，有冲突直接返回。
- `applyInboundEgressList` 对每个名单模式节点（按 ID 排序，序号 k），用 `InboundListedDirectOutbounds()` 创建一份 binder：
  - 只处理 `InboundTag` 为空或包含该节点的非探测规则；新规则的 `InboundTag` 设为 `[节点 ID]`，插在原规则**前面**（保持原有优先级）；原规则保持不变。
  - `only_listed`：插入"原条件 + 名单域名 → 绑定克隆""原条件 + 名单 IP → 绑定克隆"（名单哪一类为空就省略哪条）。
  - `except_listed`：插入"原条件 + 名单域名 → 原目标""原条件 + 名单 IP → 原目标""原条件 → 绑定克隆"。前两条随后会被 `applyEgressList` 当作普通直连规则处理（核心出站名单在这里生效），绑定克隆的标签不同，不会被再拼接一次。
  - 克隆出站：复制原 freedom 出站，`egressSourceIP = 节点 IP`，清掉网卡绑定，`Mark` 为真时设 `sockopt.Mark = hostnet.ListEgressMark`；均衡器克隆规则同核心出站名单（成员替换为克隆，并补 observatory subject）。访问来源 `accessOrigins[克隆标签]` 指向原出站。
- 核心出站名单的 `applyEgressList` 复用 binder，继续用原标签和原目标集合。保持既有核心出站名单渲染结果。组成员与备用目标只替换符合条件的 Direct，保留原探测路由、非 Direct 成员、顺序、组策略及访问归属。
- `detect.go`：`caps.InboundEgressListSupported = true`。

- [ ] **Step 1: 补测试源码。**
  - `TestXrayAllModeInboundUnchanged`：「所有流量」模式节点的渲染结果与改动前的固定 JSON 逐字节相同（固定 JSON 用改动前的提交生成并写进测试文件）。
  - `TestXrayInboundOnlyListed`：节点 in1 `only_listed` 名单 `netflix.com`，一条无域名和 IP 条件的直连默认规则 → 渲染出 `{inboundTag:["in1"], domain:["full:netflix.com"], outboundTag:"direct~inlist~0"}`，位置在原规则前。原 Direct 带独立绑定时，克隆用节点 IP、清空网卡绑定，原出站保留绑定。
  - `TestXrayInboundExceptWithNodeList`：节点 `except_listed` 名单只含 `1.1.1.1/32`，核心出站名单 `only_listed` 含 `netflix.com` → 有 `{inboundTag:["in1"], ip:["1.1.1.1/32"], domain:["full:netflix.com"], outboundTag:"direct_list_bound"}` 和 `{inboundTag:["in1"], outboundTag:"direct~inlist~0"}`。
  - `TestXrayInboundListMark`：设置强制出站 IPv4 后，`direct~inlist~0` 带 `sockopt.mark = 0x51554902`。
  - `TestXrayInboundListConflictRejected`：同类条件冲突时，渲染返回的错误 `errors.Is(err, ErrEgressListXrayConflict)`。
  - `TestXrayInboundListMixedGroup`：组含 Direct、代理和 Direct 备用目标，仅替换 Direct 标签，保留访问归属；Xray 解析新标签后使用原出站 ID。
  - `TestHostNetworkMarksInboundEgressList`：只开启节点名单也设置标记，保留同 IP 全量节点豁免；helper 缺少能力时返回错误。
  - `TestNeedsIncludesInboundEgressRuleSets`：名单独占的原生文件在所属核心可下载，禁用节点不增加依赖，同 URL 共享文件取最短刷新间隔，旧修订仍引用时清理后文件保留。
  - `TestRealXrayInboundEgressList` 沿用 `source_integration_test.go` 的双回环地址方法，从同一个入站发起名单内、外的直连请求，核对两种模式和对端读到的源 IP。
- [ ] **Step 2: 完成宿主机标记和规则集依赖。** 对照测试断言检查已有 Xray 渲染及采集归属，补齐有证据的差项。
- [ ] **Step 3: 对照 Task 6 用例核对配置输出和改动范围，执行检查见收尾。**
- [ ] **Step 4: 提交** `feat(xray): per-inbound egress lists by rule splicing`

---

### Task 7: sing-box 渲染

**Files:**
- Modify: `internal/agent/core/singbox/egress_list.go`（复用名单条件、路由匹配及组变体所需逻辑）
- Create: `internal/agent/core/singbox/inbound_egress_list.go`
- Modify: `internal/agent/core/singbox/inbound_egress.go`（旧克隆按 IP 收集入站时排除名单模式）、`internal/agent/core/singbox/render.go`（调用顺序）、`internal/agent/core/singbox/adapter.go`（`capabilities.InboundEgressListSupported = true`）
- Test: `internal/agent/core/singbox/inbound_egress_list_test.go`；真实核心用例复用 `inbound_egress_test.go` 的 `SINGBOX_BINARY` 环境变量与监听方法。

**Interfaces:**
- Consumes: Task 1；Task 6 的标签约定（`~inlist~<k>`）。
- Produces（singbox 包内部）: `func applyInboundEgressList(doc *document, state desiredstate.State, options renderOptions) error`。名单条件使用原生规则集的 `compileAddressMatchers`、`buildEgressListCondition`，克隆出站用 `routing_mark`。

规则：
- 在 `applyOutboundSource` 与 `applyEgressList` 之间调用 `applyInboundEgressList`。节点和核心两类名单共用克隆绑定逻辑，使用 `applyOutboundNetwork` 覆盖原 Direct 绑定。节点克隆用 `egressSourceIP` 标识，整机强制出站时设置 `routing_mark=0x51554902`。Xray 专属冲突门禁只作用于 Xray。
- 插入的规则：`only_listed` 为 `logical and [原匹配, {inbound:[节点 ID]}, 名单条件] → 绑定克隆`；`except_listed` 为 `logical and [原匹配, {inbound:[节点 ID]}, 名单条件] → 原目标`，后接 `logical and [原匹配, {inbound:[节点 ID]}] → 绑定克隆`。原规则没有匹配条件时省略「原匹配」。变体插在原规则前，跳过探测和非出站路由动作。处理每个节点的终结规则，保持私有 `route.final` 原值。
- `applyEgressList` 使用 `extractRouteMatch` 嵌套已经是 `logical` 的规则，让 `except_listed` 返回原目标的变体继续由核心出站名单处理。核心出站名单对已绑定的克隆保持原有跳过规则。
- `selector`/`urltest` 组内只替换符合条件的 Direct 成员，保持成员顺序、组策略及备用目标语义；`origin`/`candidates` 保留原出站 ID，用实际克隆标签索引。组与出站克隆按既有方式附加，避免影响未开启名单的渲染顺序。

- [ ] **Step 1: 补测试源码。**
  - `TestSingBoxAllModeInboundUnchanged`：同 Task 6 的逐字节对比。
  - `TestSingBoxInboundExceptListed`：渲染出上述两条规则，顺序正确，克隆出站 `inet4_bind_address` 为节点 IP。
  - `TestSingBoxInboundExceptWithNodeList`：同时开启核心出站名单时，"→ 原目标"那条再被嵌套一层核心出站名单条件，指向 `direct_list_bound`，不报错。
  - `TestSingBoxInboundListTerminalAndSharedIP`：默认规则仍应用名单，同 IP 的全量节点继续使用旧克隆，名单节点不会进旧克隆的入站作用域。
  - `TestSingBoxInboundListMixedGroup`：组内 Direct/代理及备用路径按 Task 6 的断言保留路由行为和访问归属；有强制出站时检查标记。
  - `TestRealSingBoxInboundEgressList`：用实际连接验证名单内外命中和对端读到的源 IP，与 Task 6 对齐。
- [ ] **Step 2: 实现上述渲染并接通能力上报。**
- [ ] **Step 3: 对照 Task 7 用例核对配置输出和改动范围，执行检查见收尾。**
- [ ] **Step 4: 提交** `feat(singbox): per-inbound egress lists`

---

### Task 8: 前端

**Files:**
- Modify: `web/src/modules/routing/api.ts`（`ServiceInput.purpose`、`ServiceSet.references` 新字段、列表 `purpose` 参数）
- Modify: `web/src/modules/routing/pages/ServiceRulePage.vue`（切换器、按视图过滤、隐藏 Clash 列）
- Modify: `web/src/modules/routing/components/ServiceSetEditor.vue`（用途选择；被引用或内置时只读）
- Modify: `web/src/modules/routing/pages/{RoutingRulePage,RoutingRuleEditorPage,ClientPolicyPage}.vue`（分流和订阅相关的规则集列表仅取 `routing`，含客户端策略页首次加载与刷新）
- Modify: `web/src/modules/nodes/components/detail/ServerSettings.vue`（核心出站名单只列 `egress_list`；服务器出站名单新增规则集勾选，只列符合条件的）
- Modify: `web/src/modules/nodes/api.ts`（在服务器和逐核心能力类型加 `inbound_egress_list_supported`）
- Modify: `web/src/modules/proxy/api.ts`（`Inbound`、`InboundInput` 新字段，类型复用 `nodes/api.ts` 的 `EgressMode`、`EgressList`）
- Modify: `web/src/modules/proxy/components/node-editor/{nodeEditorModel.ts,NodeAdvancedFields.vue,NodeEditorDrawer.vue}`（复用同一编辑器的加载、重置与提交）
- Modify: `web/src/modules/nodes/components/detail/ServerNodes.vue`（在现有节点/协议单元格内显示设置的出口 IP 及其模式）
- Modify: `web/src/components/ConfigDiffViewer.vue`（新增 `egress_source_mode: '出口 IP 使用方式'`、`egress_source_list: '节点出口名单'`，沿用已有 `egress_source_ip: '出口 IP'`）
- Modify: `internal/panel/deployment/diff.go`（入站公开字段加入 `egress_source_ip`、`egress_source_mode`、`egress_source_list`）；Test: `internal/panel/deployment/diff_test.go`。
- Modify: `web/src/modules/nodes/egressListModel.ts`（`parseEgressListText` 的 `host` 分支不再清空 `serviceIds`）

**Interfaces:**
- Consumes: Task 2 的 `purpose`、`references.hostLists/inbounds`；Task 4 的 `egressSourceMode/egressSourceList`。
- Produces:
  ```ts
  export type ServicePurpose = 'routing' | 'egress_list'
  // routing/api.ts 的 policyAPI:
  services(page?: number, size?: number, purpose?: ServicePurpose): Promise<Page<ServiceSet>>
  // nodes/egressListModel.ts:
  export function hostListEligible(set: ServiceSet): boolean // purpose==='egress_list' && enabled && !suffixes.length && !keywords.length && !sources.length
  ```

规则：
- 切换器状态取自 `route.query.purpose`（缺省为 `routing`），切换时用 `router.replace` 保留其他查询参数，并从第一页重新载入。创建继承视图用途，编辑用记录用途。保存后按当前视图重新载入，Clash 列及入口只显示在分流视图。
- 编辑器：内置规则集用途只读；`nodePolicies`、`clientProfiles`、`nodes`、`hostLists`、`inbounds` 任一有引用时也只读，并显示「被引用时不能修改用途」和引用位置。
- 服务器设置：按 `egress_list` 分页加载规则集；核心和服务器两份名单分别初始化和提交 `serviceIds`，服务器名单按 `hostListEligible` 筛选。未加载时保留现有选中 ID，打开页面或修改无关字段时保持已保存引用。
- 节点编辑器：选了出口 IP 且核心上报 `inbound_egress_list_supported` 时，显示「使用方式」单选（复用 `EGRESS_MODE_OPTIONS`）；选名单模式后显示名单框（`parseEgressListText(text, false, ids)`）和出口名单规则集勾选。能力缺失但已存有名单模式时，只读显示模式，并给「清除名单」按钮（把模式置 `''`）和提示「当前核心不支持出口名单，请升级 Agent 后编辑，或清除后保存」。把出口 IP 改回"跟随服务器设置"时，表单的模式置 `''`、名单清空。
- 提交：`egressSourceIp` 非空或原值有模式时，带上 `egressSourceMode` 和 `egressSourceList`；名单模式下手写和规则集都为空时，阻止提交并提示「出口名单至少填写一条或选择一个规则集」。
- 冲突等错误直接显示后端返回的消息，前端不另拼文案。

- [ ] **Step 1: 补发布差异用例。** `TestComparisonReportsInboundEgressChanges` 对照网络设置差异用例，覆盖单改 IP、增加模式和名单、清除三字段、原样保存四种情况。
- [ ] **Step 2: 完成规则集视图、三处名单表单与发布差异。** 对照本任务文案、条件和提交字段。
- [ ] **Step 3: 核对界面操作。** 切换后刷新、创建、编辑受引用规则集、旧 Agent 清除名单、切到「跟随服务器设置」、同一节点启停后名单仍在、发布差异显示三个字段。类型检查和 CI 命令见收尾。
- [ ] **Step 4: 提交** `feat(web): rule set purpose switcher and per-inbound egress lists`

---

### Task 9: 文档

**Files:**
- Modify: `docs/project-spec.md`：
  - 13.1 节：「入站出口 IP」后新增节点名单，更新优先级，明确 v1.14.0 文档中的「节点名单」指服务器级的「核心出站名单」；
  - 规则集章节（第 237 行附近）：写用途、引用约束、`references` 新字段；
  - 接口列表：节点模式及名单字段、发布差异的三个字段、规则集 `purpose`；
  - 迁移表：0170；
  - 协议字段：`inbound_egress_list_supported`。
- Modify: `docs/protocol-support-matrix.md`：GOST 不支持节点名单。
- Modify: `docs/operations.md`：名单排错，含冲突提示的含义和"除了名单里的"与核心出站名单叠加的限制。
- Modify: `docs/superpowers/specs/2026-12-01-inbound-egress-lists-design.md`：状态改为「已批准，实施中」；5.6 节"前端按它拼成中文提示"改为"由面板拼成中文提示"（与 Task 5 一致）。

- [ ] **Step 1: 修改上述文档。**
- [ ] **Step 2: 提交** `docs: per-inbound egress lists and rule set purpose`

---

### 收尾：统一检查

- [ ] 针对最终改动执行一轮本地非测试检查。`git diff --check`、`go build ./...`、`go vet ./internal/agent/... ./internal/panel/... ./internal/platform/server/... ./pkg/contracts/... ./migrations/...` 和 `npm --prefix web run typecheck`，均应返回 0。
- [ ] 获得暂存、提交和推送授权后，在 `feat/inbound-egress-lists` 的最终提交上手动运行 `gh workflow run check.yml --ref feat/inbound-egress-lists -f cores=true -f full_gate=true`。普通分支推送不会启动该工作流。核对该 SHA 的所有检查分片和真实核心任务结果，按失败输出定位问题。
- [ ] 验收时分别记录 v1.7.5 升级和在途任务回归、0169 → 0170 名单迁移、旧 Agent 能力门禁、Xray 和 sing-box 对端实测源 IP、三处名单界面与发布差异。注明各项证据和未验证项。
