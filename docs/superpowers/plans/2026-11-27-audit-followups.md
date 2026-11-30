# 2026-11-27 全面审计后续修复计划

> **状态：** 已实施下列代码修复，待审查与发布门禁。Owner 于 2026-11-27 同意 D1～D5；会话 848 追加要求连续执行各批次。接续时另获授权，将 B6 的新旧目标服务器纳入同一批次。游标清理设计待 Owner 审阅。

**来源：** Codex 会话「全面审计项目代码」（2026-11-27，基于 `9a6d731` / v1.12.3，只读静态审计）。下表是审计阶段核对源码得出的结论。

## 核实结论

| 编号 | 问题 | 结论 | 优先级 |
| --- | --- | --- | --- |
| A1 | 首次发布时主机网络或修订落盘失败，新核心继续监听 | 属实：`reconcile.go` 两个失败分支只在 `Revision > 0` 时恢复，旧修订为 0 时核心不关 | P0 |
| A2 | 回滚到修订 0 后，失败补偿可能重新拉起已撤销的监听 | 属实：`resetLocked` 只调用 `Close`，`MultiRuntime.current/expected` 不清，主机网络规则也不清（重启后 `Restore` 才清） | P0 |
| A3 | 流量队列打不开时，日志说「代理保持阻断」，实际仍启动核心 | 属实：普通启动分支照常执行 `manager.Restore`，只是不带统计钩子 | P0 |
| A4 | 启动恢复失败，节点仍报健康，托管更新就绪检查也可能通过 | 属实：失败时 `expected` 为空，`coreHealthsLocked` 默认健康；`ErrRuntimeRestore` 也不写 `startupErr` | P0 |
| A5 | 原生校验超时或临时文件错误被当成永久失败缓存在该修订 | 属实：`Validate` 的任何错误都会走 `recordPermanentFailure` | P1 |
| B1 | 备份后新增过用户，恢复在只读准备阶段中止 | 属实（静态）：新用户的身份设备以 `disabled` 并入，`newServer` 里的 `EnsureAllAccessIdentities` 要改回 `active`，但此时连接是 `query_only` | P0 |
| B2 | 隧道发布回滚失败，页面提示「已恢复原配置」 | 属实：`rollback_failed` 被映射成 `failed`，页面统一显示「已恢复原配置」 | P0 |
| B3 | 自动额度/证书发布可能覆盖刚成功的人工发布 | 属实，但窗口很窄：人工修订要在「读取已发布状态」和「入队」之间的毫秒级窗口里完成整个下发 | P2 |
| B4 | 手动清零只改 `users.used_traffic`，账本不一致，旧备份恢复会被拒 | 属实：定时清零同时清 `devices.used_traffic` 并写 `traffic_reset_at`，手动清零没有 | P1 |
| B5 | 维护模式会撤下在用账户凭据 | 代码与说明书冲突：说明书 §10.3 写「仅影响订阅，不改凭据或运行配置」，但运行配置的凭据查询有意排除了维护节点（`snapshot.go`、`inbound_access.go` 的 `n.maintenance=0 OR ?=1`） | P0 |
| B6 | 中转线路的有效凭据被无关发布撤下（两条路径） | 属实：① 运行配置按草稿 `target_inbound_id` 发凭据；② 备用渲染 `filterPublishedGroupAccess` 只查 `UserInboundGroups`，漏掉 `UserRelayGroups` | P1 |
| B7 | 用户保存/单独授权接口可以把授权加到纯中转组或出口组 | 属实：`setGrants`、`Grant` 只校验组是否存在 | P2 |
| C1 | 旧状态重建脚本停服后复查失败，直接退出，Agent 保持停止 | 属实：第二次 `confirm_update_receipts false` 返回 1，`set -e` 退出，不会走 `start_agent_services`；现有用例 `new-unconfirmed` 没有检查服务是否恢复 | P1 |
| D-1 | spool 旧核心周期的计数游标从不删除 | 属实：没有任何 `DELETE FROM traffic_cursors`；增长慢（核心重启次数 × 有流量凭据数） | P2 |
| F1 | 两个标签页操作同一入站，旧页点「停用」会反向启用 | 属实：提交的是 `!latest.enabled`，不是按钮显示的目标状态 | P1 |
| F2 | 只改服务器备注，也会覆盖弹窗打开后发生的自动续费等修改 | 属实：`saveNodeMeta` 用打开弹窗时表单里的续费日期、价格、周期、标签整体覆盖 | P1 |
| F3 | 门户跨标签页换账号后，旧页混用两个账号的状态 | 属实：会话在过期前一直用缓存，页眉和 CSRF 令牌沿用旧账号 | P2 |
| F4 | 访问记录页「账户流量」在未选用户时其实是节点核心总流量 | 属实：`AccountSummary` 未选用户时走 `ReadNodeTraffic` | P2 |

审计里还提到 README 版本号没更新：v1.12.3 已发布到 GitHub（2026-11-25，13 个附件），但 README、`docs/README.md`、`AGENTS.md`、变更记录都还写 v1.12.2，也没有 `release-notes-1.12.3.md`。放到批次 6 处理。

## Owner 决定（2026-11-27）

- **D1 维护模式的运行语义（B5）：按说明书改代码。** 维护只影响订阅、预览和离线通知，不撤凭据，不关入站。说明书 §10.3 保持现有表述。
- **D2 流量队列不可用（A3）：阻断代理。** 不启动核心，健康报告不健康，面板能看到原因；控制连接保持，以便下发修复。不做「继续服务但不计量」的降级运行。
- **D3 自动发布基线校验（B3）：修。** 入队事务核对作为基线的已发布修订没有变化，变了就放弃这次入队，下一轮重新生成。
- **D4 新增测试：同意。** 按下文各批次的「回归用例」新增并运行。每个用例先在修复前失败、修复后通过，才算证明了问题和修复；运行仍只限本批相关的最窄范围。
- **D5 发布范围：全部修完后发布 v1.12.4。** 无新迁移，不改 Agent 协议。如果 A3/A4 确实需要新状态码，先确认 v1.7.5 面板能正常显示未知码，结论报给 Owner 后再继续。打 tag、发布、推送和生产升级仍需 Owner 单独授权。

## 全局约束

- 遵守 `AGENTS.md`：不写兜底，不吞错误，不顺手重构，只改涉及的文件。
- 最低兼容 v1.7.5；预计不需要新迁移；不改 `proto/agent.proto`（如果确实需要改，先停下报告）。
- 不连生产，不提交，不打 tag，不推送，除非 Owner 另行授权。
- Go 测试用 `-p 1`，只跑本批改动直接相关的最窄检查；`deploy/linux/tests/*.sh` 由审查方在 Linux 测试机（192.168.5.36）跑，执行方只做 `bash -n`。
- 已有测试如果锁定了旧行为（例如 B2 的状态映射、B5 的维护过滤），只有在对应 D 项决定之后才能改它的期望值，并在报告中逐条列出。

---

## 批次 1：Agent 运行状态一致性（A1～A5）

涉及文件：`internal/agent/reconcile/{reconcile.go,rollback_command.go}`、`internal/agent/core/multi.go`、`internal/agent/control/control.go`、各核心适配器的 `Validate`。

### A1 首次发布失败要关掉新核心

- [x] `reconcile.go` 中主机网络失败分支（约 343 行）和落盘失败分支（约 396 行）：旧修订为 0 时，关闭刚启动的核心，主机网络恢复为空状态（`applyHostNetwork(ctx, desiredstate.State{})`），删除修订目录。任何一步失败，结果码为 `rollback_failed`，原始错误保留。
- [x] 关闭方式与 A2 的新复位方法共用，不另写一套。

### A2 复位到修订 0 要彻底

- [x] `MultiRuntime` 新增复位方法：关闭全部核心，同时清空 `current`、`expected`，并把 `initialized` 置回初始值。不改现有 `Close` 的语义，因为它还用于进程退出和交接路径。
- [x] `resetLocked` 改用这个复位方法，然后执行 `applyHostNetwork(空状态)`；写 `current.json` 失败时沿用现有恢复逻辑。
- [x] 确认复位后，下一次发布切换失败时，补偿逻辑只会关闭核心，不会重新应用旧配置。

### A4 启动恢复失败时如实报告不健康

- [x] 普通启动时 `manager.Restore` 返回 `ErrRuntimeRestore`：节点健康必须为不健康，托管更新就绪检查不能通过，除非 `AllowDegraded`。下一次发布成功后恢复正常。
- [x] 不能借用 `startupErr`，因为它会挡住后续发布，而 `ErrRuntimeRestore` 的设计意图是允许下一个修订继续发布。推荐由 Reconciler 记录这次恢复失败，`Health` 与核心状态据此报告不健康，成功发布后清除。
- [x] 优先沿用已有状态码 `core_unhealthy`；如果需要新码，先停下报告（见 D5）。

### A3 流量队列不可用时阻断代理（D2）

- [x] `queueErr != nil` 的普通启动分支不调用 `manager.Restore`，确保核心不运行；健康报告不健康，并带上可辨认的原因；控制连接保持，以便面板下发修复。
- [x] 交接分支已经把 `queueErr` 并入 `startupTransfer.err`，核对两条分支的行为一致。

### A5 临时校验错误不要永久缓存

- [x] 各核心适配器的 `Validate` 区分两类错误：「核心明确拒绝配置」（进程正常退出、退出码非零）和「执行环境错误」（超时、临时文件、启动失败）。只有前者用明确的错误类型返回。
- [x] `reconcile.go` 中校验失败只在前者时调用 `recordPermanentFailure`；后者按临时失败返回，不写回执，下次重发重新校验。
- [x] Render 失败的缓存逻辑不动（渲染是纯函数，不受环境影响）。

**回归用例：** 首次发布主机网络失败后核心已关闭；复位后下一次发布切换失败不会重启旧监听；启动恢复失败时 `Health` 不健康；队列打开失败时核心未启动；校验超时不写失败回执。

---

## 批次 2：面板发布与恢复（B1～B7）

### B1 备份恢复不能在只读阶段写库

- [x] 在 `internal/panel/user/recovery.go` 的 `PrepareRestoreTx` 末尾（候选库仍可写的事务内），对所有用户执行已有的 `ensureAccessIdentityTx`，让身份设备在恢复事务里就修整好。
- [x] 同时核对 `GrantAllProtocols` 在合并后的候选库上不会再写；如果会写，同样移进恢复事务。
- [x] 不在 `newServer` 里加「只读时跳过」的分支。只读阶段出现写入应当继续报错，这样能暴露遗漏。

### B2 隧道回滚失败要如实显示

- [x] `internal/panel/deployment/tunnels_publish.go`：`rollback_failed` 不再映射为 `failed`，结果中保留节点级 `rollback_failed`，必要时增加批次级标志。
- [x] `web/src/modules/tunnels/pages/TunnelsPage.vue`：回滚失败时显示「自动回滚失败，以下服务器可能仍运行新配置」，列出节点，不显示「已恢复原配置」，也不建议直接重试。
- [x] 执行方先找出现有的 `rollback_failed` 批次处理入口（释放节点占用、人工回滚），页面指向它；如果找不到，停下报告，不要自己新造恢复流程。
- [x] 同步说明书中隧道发布结果的相关章节。

### B4 手动清零与定时清零一致

- [x] `internal/panel/user/repository.go` `ResetTraffic`：同一事务内清零 `users.used_traffic` 和该用户全部 `devices.used_traffic`，并把 `traffic_reset_at` 写成当前时间，与 `traffic_reset.go` 一致。
- [x] 核对写入 `traffic_reset_at` 后，定时清零的下一个周期边界仍会正常触发（`traffic_reset.go` 按 `boundary > last` 判断）。在说明书里写明：手动清零发生在当期边界之后时，本期定时清零不再重复执行。

### B5 维护模式不撤凭据（D1）

- [x] 去掉运行配置凭据查询中的维护过滤，即 `user/snapshot.go` 的 `eligible` 和 `node/inbound_access.go` 的 `(n.maintenance=0 OR ?=1)`；订阅路径的维护过滤保持不变。同时核对 `node/groups.go` `expandedNodes` 中「凭据快照保留原准入」的注释与行为。
- [x] 核对维护开关的页面说明与说明书 §10.3 一致；锁定旧行为的测试按 D1 修改期望值，并在报告中列出。

### B6 中转线路凭据

- [x] 运行配置为 `linked` 规则发凭据时，按已发布快照（`published_snapshot` 的 `InboundID`）认定目标入站。按 Owner 追加授权，发布目标变更时把新旧目标都纳入同一批次，只有该批选择的规则使用已捕获的新目标。暂缓使用尚未收尾的批次所产生的自动额度基线。
- [x] `platform/server/quota_group_access.go` 备用渲染：凭据保留条件改为「`UserInboundGroups` 或该入站作为已发布 `linked` 规则目标时的 `UserRelayGroups`」任一非空。

### B3 自动发布基线校验（D3）

- [x] `deployment.Repository` 提供带「期望基线修订」的入队方法：在入队事务里比对该节点当前成功修订（`node_runtime_state.revision`）与生成时读取的基线是否一致，不一致返回明确错误。
- [x] `quota.go`、`certificate_deploy.go` 改用这个方法；收到基线变化错误时按 `quotaWait` 处理，下一轮重新生成修订。

### B7 授权用途校验

- [x] `setGrants`、`Grant`：新增授权的组必须是 `subscription` 或 `mixed` 用途；已有授权在保存时可以保留，允许撤销。违反时返回明确错误码，前端显示对应提示。

**回归用例：** 备份后新增用户再恢复，恢复成功；隧道回滚失败的接口与页面文案；手动清零后用清零前的备份恢复，不被拒绝；维护节点重新发布后保留凭据；草稿改中转目标后自动额度发布不撤旧凭据；备用渲染保留仅通过中转授权的用户；基线变化时自动发布放弃入队；向出口组新增授权被拒绝。

---

## 批次 3：运维脚本（C1）

- [x] `deploy/linux/agent-state-reset.sh`：停服后第二次 `confirm_update_receipts false` 失败时，先 `start_agent_services`，再 `exit 1`，输出原因。停服命令部分失败时同样恢复已停的服务，避免节点半停。
- [x] `deploy/linux/tests/agent-state-reset-test.sh`：`new-unconfirmed`（以及 `stop-fails`，如适用）增加「服务已重新启动」的断言。
- [x] 执行方完成两份脚本的 `bash -n`。
- [ ] 审查方在 Linux 测试机运行脚本测试。

---

## 批次 4：前端（F1、F2、F3、F4）

- [x] **F1** `ServerNodes.vue` `toggle`：目标状态取按钮显示的 `!item.enabled`。如果最新记录已经是目标状态，就不提交，只刷新列表并提示「状态已被其他页面修改」。
- [x] **F2** `ServerQuickEdit.vue`：保存时只提交相对打开弹窗时基线有改动的字段，未改的元数据字段用刚读到的最新值（`meta`），不用表单旧值。`nodeAPI.save` 的 `name`、`maintenance` 同样只在改动时取表单值。
- [x] **F3** 门户：页面切回可见时，以及写请求收到 401/403 时，重新读取 `/auth/session`；发现当前用户 ID 变了就整页重新加载，不混用两个账号的状态。
- [x] **F4** `AccessRecordPage.vue`：未选用户时，卡片标题和说明改为「节点核心流量（含端口转发）」；选了用户才显示「已采样账户流量」。后端不改。

前端检查：`vue-tsc`；在 `web/scripts/ui-regression-selftest.mjs` 为 F1、F2、F4 补相关条目并运行。

---

## 批次 5：spool 游标清理（D-1，低优先，先出设计）

- [x] 只交付一份简短设计，不写代码：说明什么时候可以安全删除某个核心周期（epoch）的游标。约束是核心交接会沿用原周期，所以只能删除「已经不是任何在运行核心的周期，且没有待上传批次引用」的游标；删除要在记账锁和同一事务里完成，并纳入完整性校验。
- [ ] Owner 审阅设计后再决定是否实施。

---

## 批次 6：文档

- [x] 补写 `docs/releases/release-notes-1.12.3.md`，把 README、`docs/README.md`、`AGENTS.md`、`docs/changelog.md` 中的「最新正式版」改为 v1.12.3（tag `9a6d731`，迁移头 0165）。发布证据只写能核实的部分（GitHub Release 时间与附件数）；门禁记录如果找不到，写「未找到记录」。
- [x] 各批次行为变更同步 `docs/project-spec.md` 对应章节：B2、B4、B7、A3 和 A4 的状态表现；B5 只需核对现有 §10.3 表述与新行为一致。

---

## 执行顺序

1. 批次 6 的版本号部分可以先做，与代码无关。
2. 批次 1 → 2 → 3 → 4 依次实施和审查；批次 3、4 与 1、2 改的文件不重叠，可以并行。
3. 全部批次完成后，统一跑一次本地检查和 Linux 门禁；通过后准备 v1.12.4 发布材料，打 tag 和发布等 Owner 授权。
4. 批次 5 单独排期。

## v1.12.4 发布交接

Owner 后续确认把「节点策略的服务器出站」纳入本版。下方的 0165 是审计修复批次自身的迁移头，合并发行的候选迁移头为 0166。新功能需完成后与审计修复共同通过门禁。[服务器出站实施计划](2026-11-27-server-egress-policy.md)

- 兼容下限为 v1.7.5，迁移头 0165，沿用现有 Agent 心跳和配置协议。发布后按现有流程先升级面板，再逐台升级 Agent。
- 面板修复备份恢复、额度清零、维护期凭据、节点组授权和自动发布基线。调整隧道目标时，同批处理新旧目标的凭据。批次回滚失败时展示受影响的服务器，以及已有批次的回滚入口。
- Agent 修复首次发布失败与回滚到空配置后的监听清理。流量队列不可用时阻断代理并保留控制连接，启动恢复失败会显示不健康。原生校验遇到临时故障时允许重试。Linux 旧状态重建在停服后复查失败时重新启动 Agent。
- 页面修复跨标签页入站开关、快速编辑覆盖续费信息、门户切换账号和节点流量标注。
- 本地检查与 Linux 门禁记录见下方。候选提交、推送、打 tag、正式发布和生产升级需分别按发布手册取得授权。游标清理仅有[设计稿](../specs/2026-11-27-spool-cursor-cleanup.md)，不列入本版运行变更。

### 接续验证

- Windows 相关 Go 回归和改动包的 `go vet` 通过，含真实 Xray 的复位检查和两项备份恢复回归。备份测试取得临时目录锁需要在沙箱外执行。
- B6 用例在修复前复现了草稿夺走旧目标凭据、失败后未回滚新目标及成功后未迁移凭据。修复后，用实际部署批次与回执验证全部通过。
- `vue-tsc`、前端回归自测、Vite 构建和两份运维脚本的 `bash -n` 通过。Vite 报告 `auth.ts` 与 `time.ts` 的循环分包警告。
- 改动文件的 `gofmt`、LF、BOM 和 `git diff --check` 检查通过。迁移和 Agent 协议无改动。
- 既有断言变动：入站开关自测覆盖旧页重复停用，并继续检查出口 IP；`TestRelaySnapshotCapturedBeforeApplyAndRetainedOnFailure` 首次发布按授权后的规则检查目标和入口两台服务器，修改监听端口仍只重发入口。
- Claude 审查（2026-11-27）：Linux 测试机运行 `agent-state-reset-test.sh` 通过（180 项）。审查后由 Claude 修复三处：
  - F2 续费价格、币种、周期改为整组比较，避免旧格式记录只改价格时丢失币种与周期，逻辑移入 `serverListModel.ts` 的 `editedNodeMeta`；
  - 复位到空配置时核心未确认停止则不清主机网络规则；
  - B6 目标先于入口的顺序遇到互为目标的规则时不再报环路，改为计划警告。
  三处各有回归用例（前端自测、`TestEmptyRuntimeKeepsHostRulesWhileCoreStillRuns`、`TestCrossTargetRulesPublishWithoutOrderingCycle`），两项 Go 用例已确认修复前失败、修复后通过；`vue-tsc`、前端自测、相关包 `go vet` 通过。
- 完整 Linux 门禁和候选提交的 GitHub Check 待执行。
