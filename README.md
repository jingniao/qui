# qui · 多节点代理控制平台

面向 1～10 名内部用户的自托管平台，用于自有或明确授权网络。中央端为 Go 单体程序（SQLite ＋ 嵌入式 Vue 前端），Node Agent 经 gRPC ＋ mTLS 主动接入；代理流量由节点处理，不经过面板。

支持用户门户与节点组订阅、分流和域名级访问控制、协议中转/代理链、设备限制、用户额度、主机观测与整机月流量。节点可同时运行官方 Xray、官方或 qui 的未修改上游 sing-box 构建，以及仅做端口转发/加密中继的 GOST 3.3.2，以及作为 Reality 防偷守卫的 qui 自建 Nginx。中央失联时保留最后成功配置，配置失败自动回滚。

最新正式版 **[v1.20.0](docs/releases/release-notes-1.20.0.md)**（2026-12-30 UTC，tag `1680ad3`，迁移头 **0174**）。管理面板重做了导航、设置、服务器详情和用户页，各功能的设置移到所在页面。v1.19.0 起，节点发布失败时可在面板查看原因。「订阅」页集中显示默认订阅和个人分流，新建智能或自定义分流时默认直连私有网络和本地域名。个人 Clash 订阅按分流名称导入，例如 `qui-防火墙模式`。Owner 可从后台侧栏免密切换到自己的用户端。面板按需加载页面和分流配置，并压缩静态资源。用户可在「订阅」为不同设备创建独立订阅，复用后台和个人规则集。v1.16.1 起，删除服务器时一并删除或改写依赖它的出站、代理链、分流规则与服务器出站组；v1.16.0 起，节点逐台发布、隧道应用（含 GOST 补装）、基础配置后升级和 Nginx 守卫安装由面板在后台执行，关闭页面不影响；v1.14.0 起，核心出站源 IP 与服务器强制出站 IP 可各自按名单选择（只有名单里的／除了名单里的）；v1.13.0 起，Reality 握手目标可用 CDN 自有域名，由 qui 自建 Nginx 按 SNI 白名单守卫防偷流量。最低兼容 **v1.7.5**，保留有效面板数据与在途任务。

生产运行版本见[运维手册](docs/operations.md#当前生产环境)，操作前须重新实机核实。发布证据见各版[发布说明](docs/README.md#发布与历史)，未实机验收项见[实施决定](docs/implementation-decisions.md)。

| 任务 | 入口 |
| --- | --- |
| 下载、安装、接入节点与升级 | [GitHub Releases](https://github.com/jingniao/qui/releases/latest)、[部署与升级](docs/deployment.md) |
| 从零安装：一键脚本、加节点、日常操作 | [安装与使用指南](docs/install-guide.md) |
| 备份恢复、证书、流量与排错 | [运维手册](docs/operations.md) |
| 理解模块、数据流与开发边界 | [架构总览](docs/architecture.md)、[项目说明书](docs/project-spec.md) |
| 查询协议与执行范围 | [协议矩阵](docs/protocol-support-matrix.md)、[设备限制](docs/device-limit.md) |
| 查找全部文档、历史与协作约定 | [文档导航](docs/README.md)、[AGENTS.md](AGENTS.md) |

## 快速开始

在 Debian/Ubuntu 面板服务器上以 root 执行（交互式，逐项可回车用默认值，汇总确认后才动手；已安装的主机上同一脚本变成更新／状态／重启／卸载菜单）。默认监听 **22550**（Web/API/订阅）与 **18880**（节点 Agent gRPC），安装时都可以改；已有安装保持自己的端口。

```sh
wget -O panel-install.sh https://raw.githubusercontent.com/jingniao/qui/main/deploy/linux/panel-install.sh
bash panel-install.sh
```

后续按[安装与使用指南](docs/install-guide.md)完成首次登录、接入节点与订阅。开发要求 Go（版本以 `go.mod` 为准）和 Node.js 22；启动与构建见[部署与升级 §2](docs/deployment.md#2-构建发布包)，检查与发布门禁见[发布手册](docs/release-runbook.md)。

仅记录域名级元数据，不解密 HTTPS、不记录正文、不提供任意远程命令。数据库、真实配置、私钥与运行状态不进入发布包。主项目尚未选择开源许可证；代理核心遵循各自上游许可并保留来源。
