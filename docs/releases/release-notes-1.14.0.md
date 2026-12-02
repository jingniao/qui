# v1.14.0

## 新功能

- **按名单选择出口 IP**：服务器设置里的「核心出站源 IP」（节点用户直连流量）和「服务器强制出站 IP」（整机流量）各自新增模式和名单，两者互不影响。模式三选一：
  - 所有流量都用这个 IP（默认，与旧版行为相同）；
  - 只有名单里的用这个 IP；
  - 除了名单里的都用这个 IP。
- **服务器名单**：只接受精确域名与 IP/CIDR，合计最多 1000 条。Agent 每 5 分钟用系统解析器解析一次域名，最近 30 分钟内出现过的地址都写入 nft 集合 `host_list4/6`。节点详情页显示等待解析和解析失败的域名。
- **节点名单**：可写精确域名、`suffix:` 后缀、`keyword:` 关键字、IP/CIDR，也可引用规则集。只作用于最终从本节点直连出网的连接；节点没选中的用户流量照旧按服务器设置出站。
  - sing-box 用 `logical` 规则实现，没有组合限制。
  - Xray 把名单条件拼进直连规则。某条直连分流策略与名单同为域名条件或同为 IP 条件时，发布会被拒绝（`egress_list_xray_conflict`），并写明是哪条策略。固定版 sing-box 不支持 xhttp，所以 xhttp 节点只能走 Xray 这条路径。
- 出口优先级：入站出口 IP ＞ 出站自身源绑定 ＞ 节点名单 ＞ 服务器强制出站（含服务器名单）＞ 系统选择。
- 设计与规则见[设计文档](../superpowers/specs/2026-11-30-egress-ip-lists-design.md)、[项目说明书 13.1](../project-spec.md)。排错见[运维手册](../operations.md)。

## 修复

- 自动续期的到期通知写明续到哪一天。
- 防偷流量守卫（Reality 握手目标）告警：
  - 写明是哪台服务器的哪个入站；
  - 常见探测错误翻译成中文，原文放在括号里；
  - 同一握手目标 24 小时内最多提醒一次，已提醒的故障恢复时补发一条恢复通知。
- 修复使用「入站出口 IP」的入站访问记录丢失：Xray 访问日志里的克隆出站标签含 `~egress~`，采集器以前不认 `~`，整行被丢弃。

## 迁移与兼容

- 新增迁移 **0169**：`nodes` 表新增 `outbound_source_mode`、`host_source_mode`（默认 `all`）和 `outbound_source_list_json`、`host_source_list_json`（默认 `{}`）。最低兼容 **v1.7.5**。
- 协议新增：
  - `CoreCapability.egress_list_supported`（18）；
  - `Capabilities.egress_list_supported`（35）、`host_source_list_supported`（36）；
  - `Heartbeat.host_list_status`（40）；
  - helper 能力 `host_list`。
- 期望状态新增的名单字段都是 `omitempty`。保持「所有流量」模式时，下发内容与旧版逐字节相同，旧 Agent 不受影响。
- 只有开启名单模式才需要 v1.14.0 的 Agent，节点名单还需要 Xray 或 sing-box 核心。旧 Agent 会被拒绝发布：节点名单返回 `egress_list_unsupported`，服务器名单返回 `host_source_list_unsupported`，GOST 返回 `egress_list_unsupported_core`。升级 Agent 用 `qui-update --component agent`。

## 验证

- 全部测试在 GitHub Actions 上运行，未跑本地完整门禁。
- 第一次检查 [46784247803](https://github.com/jingniao/qui/actions/runs/46784247803)（`4a4cd40`）：
  - `rest` 分片的 `TestScanIgnoresFieldsFromNewerPanels` 失败。原因是测试用的节点行没有迁移 0169 新增的 4 列。
  - `4964353` 在这行补上 4 列，期望值未改。
- 发布提交 `4964353` 的检查 [46788092444](https://github.com/jingniao/qui/actions/runs/46788092444)：
  - 四个检查分片与汇总首轮通过。
  - 真实核心首轮失败一个用例：`TestRealSS2022ImportedAES256Connections/S0-SS-02/mihomo-yaml/wrong-key`，mihomo 日志为 `listen tcp :42169: bind: address already in use`，即测试临时选的端口被占用。该用例与本次改动无关，在第一次检查中已通过。
  - 按发布门禁只重跑失败任务一次，通过。

## 发布记录

- 标签 `v1.14.0` 对应 `49643537e94acd48423cb5f6fa9993ff3950d448`。[GitHub 发布任务](https://github.com/jingniao/qui/actions/runs/46796720592)
- [GitHub Release](https://github.com/jingniao/qui/releases/tag/v1.14.0) 于 2026-12-02 02:52:04 UTC 发布，17 个附件齐全：
  - 面板/Agent 归档 2 个；
  - 独立 Agent 与清单各 2 个；
  - qui sing-box 1.14.4 与 qui Nginx 1.30.8 的归档及溯源各 4 个；
  - `SHA256SUMS`、`node-install.sh`、`panel-install.sh`。
- 下载核对 amd64 的面板归档、Agent 二进制与清单，三者与 `SHA256SUMS` 一致；清单版本为 `1.14.0`。

## 未覆盖

- 两种名单模式未做实机验收：服务器名单的 nft 改写与域名解析，节点名单在 Xray/sing-box 上的实际出口。
- 生产未升级。
