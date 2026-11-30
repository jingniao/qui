# v1.13.0

## 新增与改进

- **Reality 防偷流量（SNI 守卫）**：Reality 入站可开启 `sni_guard`，握手目标改用开启 CDN 的自有域名，就近握手，降低 mihomo/OpenClash 每个连接重新握手的延迟。节点运行 qui 自建的静态 Nginx（新核心 `nginx`，1.30.8 + OpenSSL 3.5.9，amd64/arm64）。它只监听 Agent 私有回环端口，按 SNI 白名单把握手原样透传给握手目标，其余域名（含无 SNI）回 TLS alert，节点不会变成免费的 CDN 中转。
  - 用户核心渲染时把守卫入站的握手目标改写到守卫端口；守卫先于用户核心切换、后于它们回滚；有守卫入站但未装 Nginx 时拒绝发布，不降级直连。
  - 守卫健康 = 进程存活 + 端口可连 + 随机域名被拒。握手目标每分钟经守卫测一次延迟，连续 3 次失败发「Reality 握手目标异常」告警，一次故障只告警一次；目标故障不重启守卫、不计入健康。
  - 编辑器的「防偷流量（SNI 守卫）」开关在未装 Nginx 时弹出安装确认并自动安装；旧 Agent 提示先升级。Reality 预设可带守卫开关。服务器详情显示每条路由的握手延迟，发布预览列出守卫放行的域名与目标。
  - 拒绝落在 CDN 平台共享域名（`cloudfront.net`、`workers.dev`、`pages.dev`）下的守卫域名；同一域名（不分大小写）在守卫入站间只能对应一个握手目标。
  - 安装器、`node-install.sh`、`qui-update` 支持 `nginx` 组件；Agent 最多 4 个核心。
- **路由策略**：服务集支持文件夹分组；新增节点策略发布状态接口，路由页按文件夹分组显示。

## 迁移与兼容

- 迁移 **0167**：`service_set_folders` 与 `service_sets.folder_id`。
- 迁移 **0168**：`nodes.nginx_core_supported`；重建 `core_update_tasks`、`core_remove_tasks`，组件约束加入 `nginx`。
- 协议：`Hello.nginx_core_supported`（22）、`CoreStatus.guard_targets`（6）。旧 Agent 不上报能力位，面板不允许其开启守卫。
- 发布迁移头 **0168**，最低兼容 **v1.7.5**。未开启 `sni_guard` 时不运行 Nginx，用户核心的握手目标不改写，编辑器提交的入站数据也不带该字段。

## 验证

- 按 Owner 2026-11-30 要求，全部测试在 GitHub Actions 上运行，未跑本地 Linux 完整门禁。
- 发布提交 `39b1d6f` 的 [GitHub Check](https://github.com/jingniao/qui/actions/runs/46422526201)（`full_gate`、`cores` 开启）全部通过：四个检查分片、真实核心（含 Nginx 守卫真实测试 4 项与 amd64/arm64 Nginx 构建）、qui sing-box 复现构建与发布预演。
- 首次运行 [46411100157](https://github.com/jingniao/qui/actions/runs/46411100157)（`b103a74`）失败：`ubuntu-latest` 已是 Ubuntu 26.04，没有 `qemu-user-static`，arm64 Nginx 无法构建；同次 GOST `TestRealX0TunnelPathsAndRecovery/entry-mid-exit` 因并行测试包随机端口撞车（`address already in use`）失败一次。改用 `qemu-user-binfmt` 后 [46415269715](https://github.com/jingniao/qui/actions/runs/46415269715)（`3d1ef57`）全部通过，该 GOST 用例同时通过。

## 发布记录

- 标签 `v1.13.0` 对应 `39b1d6f4b7829b22ec35e59092b83705447b21b8`。[GitHub 发布任务](https://github.com/jingniao/qui/actions/runs/46425951310)
- [GitHub Release](https://github.com/jingniao/qui/releases/tag/v1.13.0) 于 2026-11-30 13:24:20 UTC 发布，13 个附件。**缺少 Nginx 守卫归档**：发布任务构建了 `nginx-1.30.8-qui.1-linux-{amd64,arm64}.tar.gz` 并写入 `SHA256SUMS`，但上传步骤手写附件清单漏了它们，节点无法安装 Nginx。已在 [v1.13.2](release-notes-1.13.2.md) 修复，请直接使用 v1.13.1。

## 未覆盖

- 设计文档 §7 的 t3 实机验证（Cloudflare / CloudFront 自有域名，特别是 mihomo 分段 ClientHello）尚未执行，需 Owner 提供 CDN 域名。
- 生产未升级。
