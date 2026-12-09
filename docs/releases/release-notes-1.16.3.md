# v1.16.3

## 改进

- **全局模式只列节点**（mihomo 订阅）：mihomo 内置的 `GLOBAL` 组会列出所有分流组，客户端切到全局后仍能看到「流媒体」「AI」这类组。现在 mihomo 订阅末尾自带 `GLOBAL` 组（select），成员是全部输出节点，最后一项是 `DIRECT`。
  - 适用于 Clash Verge、FlClash、Clash Meta for Android 等 mihomo 客户端；规则模式不变。客户端需更新一次订阅。
  - legacy Clash（Clash for Windows、ClashX）的内核总是自建 `GLOBAL`，不输出。sing-box 片段与 URI 列表没有模式切换。
  - 规则模板仍不能把分组命名为 `GLOBAL`。

## 修复

- **自动清理去掉了服务器出站**：删除对象后的 `auto: relay cleanup` 修订只保留有数据库记录的出站，把快照为「服务器出站」临时生成的出站也删掉了。
  - 生产上删除台湾 wap 后，香港 阿里国际*1 的分流规则「红姐 ai，分流」指向已不存在的 `_server_egress_to_<马纳萨斯>`，Agent 渲染失败（修订 #280、#282、#284，`render_failed`）。
  - 美国 CC 的服务器出站监听失去 `_server_egress_direct`，自动清理连续 273 次校验失败（`managed egress relay requires a private authenticated inbound and a host-network default outbound`）。
  - 现在 `_server_egress_direct` 与目标服务器未删除的 `_server_egress_to_<id>` 照常保留；目标已删除的出站或代理链连同指向它的分流规则一起去掉，备用目标被删的改为失败阻断。升级后，两台服务器在下次重试（最多 30 分钟）时发布成功。
- **总览把已删除服务器的取消下发当成发布失败**：结果为 `node_deleted` 的修订不再列入「待处理问题」。

## 迁移与兼容

- 无新迁移，迁移头仍为 **0171**。Agent 无变化。最低兼容 **v1.7.5**。

## 验证

- 全部测试在 GitHub Actions 上运行。本地做了 `gofmt`、`go vet` 与前端类型检查。
- 本地排查与验证：
  - 只读读取生产修订 #270 与 #282，用生产配置密钥在本机解开比对，确认 #282 缺少 `_server_egress_to_<马纳萨斯>`。
  - 新程序在本机生产数据副本上为美国 CC 生成的清理修订保留 `_server_egress_direct`，只去掉已删除的 hysteria2 入站。
  - 下载 mihomo 1.19.33（与真实核心套件同版本），确认它使用订阅里的 `GLOBAL` 组；本机副本生成的真实订阅 `mihomo -t` 通过。验证用的文件含凭据，已删除。
  - 有一次在本机运行了前端自测 `ui-regression-selftest.mjs`，违反「测试只在 GitHub 运行」的约定，已向 Owner 说明。
- GitHub 检查：
  - [48204451059](https://github.com/jingniao/qui/actions/runs/48204451059)（`17c367e`）：`rest` 分片的前端自测失败。总览原先按「是否在服务器列表中」过滤，藏掉了列表外服务器的正常失败；`cf6205c` 改为只跳过 `node_deleted`，[48206001251](https://github.com/jingniao/qui/actions/runs/48206001251) 通过。
  - [48206892095](https://github.com/jingniao/qui/actions/runs/48206892095)（`0f66419`，含真实核心）：真实核心三个任务与汇总通过；`rest` 分片 `TestRelayedSubscriptionGoldens` 的 6 个中转订阅样本缺少新的 `GLOBAL` 组。`6dff9d0` 按检查日志里的实际输出更新这 6 个样本，只改 clash 一项。
  - 发布提交 `6dff9d0` 的检查 [48208446049](https://github.com/jingniao/qui/actions/runs/48208446049)：四个检查分片与汇总通过。
- 改了期望的测试：`TestImportedRenamePreservesReferencesAndSubscription`、`TestSS2022OmissionsPreserveRejectAndChainDependencies` 与 `TestProfilePreview`按末尾多一个 `GLOBAL` 组计数；`meta.yaml` 与 6 个中转样本加入 `GLOBAL` 组。未新增测试。

## 发布记录

- 标签 `v1.16.3` 对应 `6dff9d0`。[GitHub 发布任务](https://github.com/jingniao/qui/actions/runs/48210237002)
- [GitHub Release](https://github.com/jingniao/qui/releases/tag/v1.16.3) 于 2026-12-09 02:18:02 UTC 发布，17 个附件齐全；下载核对 amd64 的面板归档、Agent 二进制与清单，三者与 `SHA256SUMS` 一致，清单版本为 `1.16.3`。

## 未覆盖

- 香港 阿里国际*1 与美国 CC 的自动清理在真实 Agent 上的结果，要等生产升级后核对。
- 未在 Clash Verge、FlClash 等客户端上实机查看全局模式。
- 生产未升级，生产面板为 1.16.2。
