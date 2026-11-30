# v1.13.2

## 修复

- v1.13.0 的 GitHub Release 缺少 qui Nginx 守卫归档（`nginx-1.30.8-qui.1-linux-{amd64,arm64}.tar.gz` 及溯源文件），「代理核心」安装页找不到可装的 Nginx，编辑器开启防偷流量也装不上。发布任务改为上传 `SHA256SUMS` 列出的全部归档与溯源文件，以后新增的构建不会再漏传。
- v1.13.1 的发布任务把 Agent 二进制与清单上传两次而失败，v1.13.1 没有 Release；改为只按 `SHA256SUMS` 上传一次。
- 节点编辑抽屉里开启「防偷流量（SNI 守卫）」时，Nginx 安装确认框被压在抽屉下面。确认框层级提到所有抽屉之上。

## 迁移与兼容

无新迁移，迁移头保持 **0168**，最低兼容 **v1.7.5**。v1.13.0 面板安装 Nginx 时也会选中 v1.13.2 发布中的 Nginx 1.30.8。

标签 `v1.13.1`（`9f6a0c9`）没有 GitHub Release：按 SHA256SUMS 上传附件后，Agent 二进制被重复上传，GitHub 拒绝创建发布（`ReleaseAsset.name already exists`），草稿已自动删除。v1.13.2 去掉重复上传，代码与 v1.13.1 只差这一处发布流程。

## 验证

- 全部测试在 GitHub Actions 上运行（Owner 2026-11-30 要求），未跑本地 Linux 完整门禁。
- `9f6a0c9`（Nginx 附件与确认框修复）的 [GitHub Check](https://github.com/jingniao/qui/actions/runs/46480891765)（`full_gate`、`cores` 开启）全部通过。
- 发布提交 `94d2ab0` 的 [GitHub Check](https://github.com/jingniao/qui/actions/runs/46488117153) 四个检查分片首轮通过；真实核心首轮 `internal/agent/core/singbox` 的 `TestNativeHysteria2AndTUICAuthenticatedTCPAndUDP/tuic` 失败（sing-box 启动时退出）。与上一轮全绿相比只改了发布流程和一个 CSS 类，按发布门禁只重跑失败任务一次，通过。

## 发布记录

- 标签 `v1.13.2` 对应 `94d2ab0b89463224d8bf629fae4a9fac88677f22`。[GitHub 发布任务](https://github.com/jingniao/qui/actions/runs/46498190062)
- [GitHub Release](https://github.com/jingniao/qui/releases/tag/v1.13.2) 于 2026-11-30 19:55:34 UTC 发布，17 个附件齐全：面板/Agent 归档 2 个、独立 Agent 与清单各 2 个、qui sing-box 与 qui Nginx 归档及溯源各 4 个、`SHA256SUMS`、`node-install.sh`、`panel-install.sh`。下载核对两个 Nginx 归档与 `SHA256SUMS` 一致，amd64 归档内含 `nginx`、`LICENSE`、`LICENSE.openssl`。

## 未覆盖

- 设计文档 §7 的 t3 实机验证（Cloudflare / CloudFront 自有域名，特别是 mihomo 分段 ClientHello）尚未执行，需 Owner 提供 CDN 域名。
- 生产未升级。
