# v1.15.0

本说明在 2026-12-08 补写，内容依据 `v1.14.0..v1.15.0` 的提交、当时的项目说明书与 GitHub 运行记录。

## 新功能

- **节点出口名单**：入站编辑器选了「出口 IP」后，可以再选模式和名单。
  - `only_listed`：名单内的直连流量用这个 IP；`except_listed`：名单外的直连流量用这个 IP。其余流量照旧按服务器设置出站。
  - 名单可写精确域名、`suffix:` 后缀、`keyword:` 关键字、IP/CIDR，也可引用最多 32 个出口名单规则集。手写最多 2000 条，面板展开后最多 50000 条，展开结果为空时拒绝发布。
  - 命中名单模式时，节点出口 IP 优先于 Direct 出站自身的源地址绑定。
  - 选中的连接用 `<tag>~inlist~<k>` 克隆出站，访问记录和流量统计仍归原节点与出站。服务器强制出站开启时，克隆连接打 `0x51554902` 标记豁免。
  - Xray 通过拼接规则实现。直连分流策略与名单有共同匹配类别（域名或 IP）时拒绝发布（`egress_list_xray_conflict`），面板列出全部冲突的服务器、节点、策略和条目。只有策略的用户或设备范围覆盖该入站凭据时才算冲突。sing-box 用逻辑路由组合条件，没有这个限制。
- **规则集用途**：规则集分为「分流规则集」（`routing`）和「出口名单规则集」（`egress_list`），规则集页按用途分两个视图，新建时继承当前视图的用途，内置规则集固定为分流用途。
  - 节点分流、客户端策略和订阅 `RULE-SET` 只能引用分流规则集。核心出站名单、服务器出站名单和节点出口名单只能引用出口名单规则集。用途不符返回 `service_set_purpose_mismatch`。
  - 服务器出站名单及其引用的规则集不接受通配符域名；核心出站名单和节点出口名单引用的规则集可以有。

## 修复

- 任务记录里的内核更新任务改用内核回执格式解码。

## 迁移与兼容

- 新增迁移 **0170**：
  - `inbounds` 新增 `egress_source_mode`（默认 `all`）和 `egress_source_list_json`（默认 `{}`）。
  - `service_sets` 新增 `purpose`（默认 `routing`）。
  - v1.14.0 核心出站名单已引用的规则集，各复制一份出口名单用途的副本（连同条目、外部来源、缓存和版本），名单改指向副本。副本名为「原名（出口名单）」，该名已存在时为「原名（出口名单 <新 ID 前 6 位>）」。原规则集继续用于分流，两边不再共用。
- 协议新增 `Capabilities.inbound_egress_list_supported`（37）和 `CoreCapability.inbound_egress_list_supported`（19）。
- 保持「所有流量」模式时不序列化模式和名单，旧 Agent 不受影响。使用节点出口名单需要 v1.15.0 的 Agent 和 Xray 或 sing-box 核心：旧 Agent 返回 `inbound_egress_list_unsupported`，GOST 返回 `inbound_egress_list_unsupported_core`。最低兼容 **v1.7.5**。

## 构建与检查

- 真实核心检查拆成三个并行任务：官方核心套件、qui sing-box 套件、发布试构建；汇总任务 `cores` 要求三者通过，并比较两边的 sing-box 归档是否逐字节相同。
- 发布构建中 sing-box 与 Nginx 并行构建。
- 真实核心任务读取 sing-box 与 mihomo 发布信息时改用任务令牌，避免共享出口的匿名 API 限额返回 403。

## 验证

- 全部测试在 GitHub Actions 上运行，未跑本地完整门禁。
- 发布提交之前，`46af7a7`、`eae0d52`、`5e812c6`、`ae46785` 上的检查各失败一次。随后依次修复：
  - 两个前端自测的测试桩缺少新依赖（`82858d1` 补出口名单辅助函数，`38ed08c` 补 `useRouter`）；
  - 测试夹具的规则集名与内置「流媒体」重名，插入失败（`ae46785`）；
  - 真实核心任务读取发布信息遇到匿名 API 限额（`6d8767f`）。
  - `6d8767f` 的检查 [46897808405](https://github.com/jingniao/qui/actions/runs/46897808405) 通过。
- 发布提交 `84786f0` 的检查 [46916018098](https://github.com/jingniao/qui/actions/runs/46916018098)：四个检查分片、三个真实核心任务及汇总全部首轮通过。

## 发布记录

- 标签 `v1.15.0` 对应 `84786f02cada1c3f8bacd58aa194703b69fc4e94`。[GitHub 发布任务](https://github.com/jingniao/qui/actions/runs/46919348358)
- [GitHub Release](https://github.com/jingniao/qui/releases/tag/v1.15.0) 于 2026-12-02 15:59:29 UTC 发布，17 个附件齐全：
  - 面板/Agent 归档 2 个；
  - 独立 Agent 与清单各 2 个；
  - qui sing-box 1.14.4 与 qui Nginx 1.30.8 的归档及溯源各 4 个；
  - `SHA256SUMS`、`node-install.sh`、`panel-install.sh`。
- 补写时下载核对 amd64 的面板归档、Agent 二进制与清单，三者与 `SHA256SUMS` 一致；清单版本为 `1.15.0`。

## 未覆盖

- 节点出口名单未做实机验收：Xray 与 sing-box 上的实际出口、服务器强制出站开启时的豁免。
- 生产未升级。
