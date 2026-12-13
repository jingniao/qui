# v1.18.4 发布说明

[下载正式版](https://github.com/jingniao/qui/releases/tag/v1.18.4) · 2026-12-13 UTC · 最低兼容 v1.7.5

## 服务器设置

在「服务器 → 设置 → 出站网络」中，核心出站源 IP、核心出站网卡、服务器强制出站 IPv4 和 IPv6 均可下拉选择。

- 地址按 IP 版本筛选并标注来源。连接对端可能是 NAT 地址，选择前请确认该地址可在服务器上绑定。
- 网卡列表标明默认路由。已保存但当前未上报的值仍可见，内网地址等可手动填写。
- 选择「系统默认」清除对应设置。保存后需发布配置才能生效。

## 发布记录

- [发布提交 cffaaec](https://github.com/jingniao/qui/commit/cffaaecfffa810352193a16187d0d1c3fe4e7b03) · [GitHub Actions 检查与发布](https://github.com/jingniao/qui/actions/runs/49081986946)
- GitHub 完整检查、真实内核测试、双架构构建、签名与发布在一次运行中通过，耗时 12 分 41 秒。17 个附件已上传，SHA256SUMS 中的 14 项与 GitHub 记录的文件摘要一致。
- 本版仅调整面板前端，无新增数据库迁移，迁移头仍为 `0173`。未升级生产面板或 Agent。
