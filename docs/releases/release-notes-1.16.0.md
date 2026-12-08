# v1.16.0

## 新功能

- **后台操作任务**：以下多步操作改由面板在后台执行，页面只发起、显示进度，并提供继续和停止。关闭页面、刷新或换浏览器都不影响执行，重新打开页面会接着显示进度。
  - 分流规则页「发布到节点」：逐台发布，前一台确认或失败后再提交下一台。单台最多等 10 分钟，超时未确认时任务暂停，可选择「继续」「跳过这台继续」或「结束任务」。
  - 隧道与规则保存后的应用（新接口 `POST /tunnels/apply`）：先同步检查配置，通过后由后台为缺少 GOST 的服务器先发布基础配置（仅限从未确认过配置的服务器），再安装 GOST，最后下发隧道。
  - 版本页的「先发布基础配置再升级」：适用于 Agent 升级和内核安装。各服务器并行，基础配置确认后排队升级。
  - 节点编辑器里 Nginx 防偷守卫的安装。
  - 同一种类同时只能有一个未结束的任务，否则返回 409 `operation_job_active`。规则见[项目说明书第 26.10 节](../project-spec.md)与[设计文档](../superpowers/specs/2026-12-03-server-side-operation-jobs-design.md)。
- **服务器出站名单可引用含后缀的规则集**：规则集里的域名后缀、关键字和通配符域名在服务器名单中不生效，只取精确域名和 IP/CIDR。服务器设置里会提示每个规则集有多少条不生效。含外部来源的规则集仍不能引用。
- **服务器详情**：
  - 去掉概况页底部的「节点」「出站网络」「协议能力」「最近事件」卡片。
  - 「监控」移到第二个页签。
  - 安装了防偷守卫的服务器，在监控页的指标网格里显示「Reality 握手目标延迟」卡片。以前的守卫延迟读的是不带守卫结果的心跳，始终显示不出来；现在改读运行时快照。
  - 「剩余价值」按总览页选择的展示币种换算，悬停显示原币种金额。
- **系统设置**：宽屏改为两列布局，短表单并排，表格和列表占满整行。已保存的 Reality 预设默认折叠为一行。
- **总览用户卡片**：已用流量旁注明重置周期（不重置／每月重置／每 30 天重置）。

## 迁移与兼容

- 新增迁移 **0171**：`operation_jobs` 与 `operation_job_steps` 两张表。最低兼容 **v1.7.5**。
- 备份恢复要求当前面板没有未结束的后台任务。恢复后清空备份里的任务记录，不会续跑。
- 原有接口 `POST /nodes/{id}/publish`、`POST /nodes/{id}/baseline`、`POST /tunnels/publish` 保留，行为不变。
- Agent 协议无变化，不要求升级 Agent。

## 验证

- 全部测试在 GitHub Actions 上运行，未跑本地完整门禁。发布前本地只做了静态检查：改动的 Go 文件 `gofmt`、`go vet`、前端类型检查与构建。
- 第一次检查 [48060949812](https://github.com/jingniao/qui/actions/runs/48060949812)（`824eef5`，含真实核心）：
  - `server` 分片和两个真实核心任务失败，失败用例都是 `TestEveryAdminRouteRefusesAPortalSession` 与 `TestEveryPortalRouteRefusesAnAdminSession`。
  - 原因是新增的 8 个后台任务路由和 `POST /api/v1/tunnels/apply` 没有登记到 `internal/platform/server/testdata/portal_route_coverage.txt`。
  - `2aa5784` 补登记这 9 条路由，测试代码未改。
- 发布提交 `2aa5784` 的检查 [48063452689](https://github.com/jingniao/qui/actions/runs/48063452689)：四个检查分片、三个真实核心任务及汇总全部首轮通过。

## 发布记录

- 标签 `v1.16.0` 对应 `2aa5784df5d646ff05b5128d2faac15163f00abd`。[GitHub 发布任务](https://github.com/jingniao/qui/actions/runs/48065716222)
- [GitHub Release](https://github.com/jingniao/qui/releases/tag/v1.16.0) 于 2026-12-08 13:11:29 UTC 发布，17 个附件齐全：
  - 面板/Agent 归档 2 个；
  - 独立 Agent 与清单各 2 个；
  - qui sing-box 1.14.4 与 qui Nginx 1.30.8 的归档及溯源各 4 个；
  - `SHA256SUMS`、`node-install.sh`、`panel-install.sh`。
- 下载核对 amd64 的面板归档、Agent 二进制与清单，三者与 `SHA256SUMS` 一致；清单版本为 `1.16.0`。

## 未覆盖

- 后台任务未做实机验收：逐台发布的暂停与继续、隧道应用中的 GOST 补装、基础配置后升级、Nginx 守卫安装、面板重启后续跑。
- 生产未升级。
