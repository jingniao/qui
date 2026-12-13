# 发布流程手册（提交到 main 并发布新版本）

本文面向接手发布工作的人或 AI，按顺序给出从“改动完成”到“GitHub 发布、生产升级与文档入库”的完整步骤。规则来源为[项目说明书](project-spec.md)第 32 节、[部署与升级](deployment.md)第 2、5 节与 `.github/workflows/check.yml`；如有冲突以上述文档为准并同步修正本文。

发布只需在 GitHub Actions 运行一次 Check。测试与双架构构建并行，同一次运行通过后复用归档签名并发布。推送标签不会触发构建。

## 0. 必须遵守的规则

- **Owner 授权** 提交推送和发布需要明确授权。启动正式流程前确认版本号及自动打标签、发布的授权。升级生产另行授权。
- **检查** 日常按范围检查，发版在 GitHub 上强制完整检查与真实核测试，无需另跑本地发布门禁。

- **生产配置不改写：** 升级只替换程序，不改写已有 `/etc/proxy-panel/config.yaml`（新装默认端口 22550／18880；生产实际端口与运行状态须在操作前核实）。
- **不在生产上随手运行程序：** 例如不带参数执行 `proxy-panel` 会按默认配置启动；仅执行本文明确列出的命令。
- **前端规则：** 不可用选项直接隐藏而非置灰（请求中按钮、编辑表单当前值、只读展示除外）；不擅自替换已有页面布局。
- **文件格式：** 全部文本文件须 LF、无 BOM；`deploy/`、`scripts/` 下 `.sh` 须保留 `100755` 可执行位。**Windows 新建 `.sh` 默认登记为 `100644`**，提交前须执行 `git update-index --chmod=+x <文件>`，否则 Linux 门禁与 CI 失败。
- **提交署名：** 提交信息末尾带当前会话要求的 `Co-Authored-By` 行。

## 1. 版本号与分支

- 版本格式为 `X.Y.Z` 或 `X.Y.Z-rc.N`，tag 为 `vX.Y.Z`。RC tag 会发布为 GitHub 预发布，`qui-update` 省略 `--version` 时不选中。
- 版本号由 Owner 决定：通常仅修复/小功能且无迁移升补丁号，有新迁移或较大功能升次版本号，必要时先发 RC。
- 工作分支 `<branch>` 与 `main` 保持一致；发布时两者快进推送到同一提交：`git push origin <branch>` 与 `git push origin <branch>:main`（禁止强推）。仓库 `github.com/jingniao/qui` 为公开仓库，**禁止提交密码、令牌、私钥或生产登录信息**。
- 新增迁移只能新加文件（当前迁移头见[项目说明书](project-spec.md#当前状态)，如 `0158` 之后顺延编号），不能修改已应用的迁移；同时同步测试里的旧结构回退夹具，否则归档/迁移测试会失败。

## 2. 日常增量检查（`scripts/quick-check.sh`）

日常改动使用按改动范围裁剪的快速检查（约 2–10 分钟），Go 改动会先对改动的 `.go` 运行 `gofmt -l`：

```sh
bash scripts/quick-check.sh                                  # 与 HEAD 比较
bash scripts/quick-check.sh --base <rev>                     # 与指定提交比较
bash scripts/quick-check.sh --dry-run                        # 仅打印将执行的命令
bash scripts/quick-check.sh --release --base <上一个 tag>    # 发布批次：仅快速检查，测试交给门禁
```

改动文件 = `git diff --name-only <base>` 加未跟踪文件，按命中范围叠加执行，末行输出 `QUICK-CHECK PASS` 或 `FAIL`：

| 触及 | 执行 |
| --- | --- |
| 只有 Markdown | 仅检查 CR/BOM |
| `web/**` | `npm --prefix web run typecheck`、`npm --prefix web run build`、全部 `web/scripts/*-selftest.mjs` |
| `deploy/**`、`scripts/*.sh` | 改动脚本的 `bash -n` 与相关 `deploy/linux/tests/*.sh`；非 `100755` 时告警 |
| Go | 改动包及其模块内依赖包的 `go vet` 与 `go test`（Windows 带 `-p 1`） |
| agent／proto／pkg／contracts 或真实核相关包 | 真实核测试（本机无核心时到 Linux 测试机运行） |
| `migrations/**`、`.github/**` | 要求跑完整门禁（第 4 节） |

**发布批次用 `--release`**：准备提交并紧接着跑完整门禁时，运行 `bash scripts/quick-check.sh --release --base <上一个 tag>`。它保留 CR/BOM、前端检查/构建/自测、`bash -n`、执行位、`gofmt` 与 `go vet`（含测试编译），跳过与门禁重复的 `go test`、`deploy/linux/tests` 与真实核测试，并隐含 `--allow-full-gate-later`（约 1–2 分钟）。日常小改动仍不带 `--release`。

Go 工具链可用仓库 `.tools/go/bin/go.exe`（配 `GOTOOLCHAIN=local` 及 `.tools` 下的 `GOCACHE`/`GOPATH`）或 `PATH` 上的 Go（版本按 `go.mod`）。提交前另核对 `git diff --stat`、LF/无 BOM、新测试脚本已登记到 `scripts/check.sh` 且具备 `100755`。

## 3. 提交与推送（需 Owner 同意）

1. `git add` 预期文件，`git status` 确认无多余文件（如临时报告、`web/dist`）。
2. 核对新增/改动脚本执行位：`git ls-files -s <文件>` 须为 `100755`，否则 `git update-index --chmod=+x <文件>`。
3. 提交信息首行用 `type(scope): 摘要` 风格；发布提交可用 `release vX.Y.Z: <要点>`。
4. 推送工作分支并快进 `main`（见第 1 节）。

## 4. 单次发布

核对远端 main 提交。在 Actions → Check → Run workflow 选择 main，填写带 v 的 version，勾选 Publish 后运行一次。也可使用以下命令，替换版本号后只执行一次。

```sh
gh workflow run check.yml --ref main -f version=vX.Y.Z -F publish=true
```

- 只填版本号、保留 publish=false 即演练。演练同样构建指定版本并验证传输后的归档，跳过签名、标签和发布。
- 不填版本号且不勾选发布时，仅按 cores 和 full_gate 选项检查。每周定时检查不会发布。
- 指定版本自动启用完整四分片检查和三组内核任务。双架构安装包在 cores-release 构建一次。cores 核对校验和，并与独立构建的 sing-box 逐字节比较。
- check 和 cores 都成功后，release 下载同次运行的 verified-archives，校验后签名，给本次运行的提交打标签并发布。RC 标记为预发布，跳过正式版 Agent 签名。
- 检查失败或取消时不发布。定位偶发失败后可在原运行重跑失败任务。归档保留三天，过期后重新运行全部任务。代码改变需重新发起。已有同名标签只允许指向本次 SHA，禁止覆盖或擅自删除。

## 5. 核对 GitHub Release

核对版本、标签对应的提交，以及以下附件。正式版的签名清单和二进制仅在发布阶段生成。

- Nginx 双架构归档及各自来源记录
- `proxy-control-X.Y.Z-linux-amd64.tar.gz`、`proxy-control-X.Y.Z-linux-arm64.tar.gz`
- `sing-box-<版本>-qui.<序号>-linux-{amd64,arm64}.tar.gz` 及各自 `.provenance.txt`
- `proxy-agent-X.Y.Z-linux-amd64.bin`、`proxy-agent-X.Y.Z-linux-arm64.bin` 及各自 `.manifest.json`（Ed25519 官方签名清单，由 Repository Secret `AGENT_SIGNING_KEY` 签发，正式版缺失会直接失败）
- `SHA256SUMS`、`node-install.sh`、`panel-install.sh`

## 6. 升级生产（需 Owner 单独同意）

生产环境登记见[当前生产环境](operations.md#当前生产环境)（登录方式由 Owner 提供，不写入仓库）。**每次生产操作前必须实机核实当前主机版本、配置与节点清单**，不沿用历史记录推断。

1. **记录基线：** 核实面板与各节点 `proxy-panel --version`／`proxy-agent --version`、面板 API 节点列表（在线状态与当前修订号）及服务状态（`systemctl show proxy-panel -p ActiveState,NRestarts`；Alpine 用 `rc-service proxy-agent status`）。
2. **建立恢复点：** 通过面板 API 创建并校验加密备份（`POST /api/v1/backups` 与 `POST /api/v1/backups/{id}/verify`，需 Owner 会话与 CSRF），记录备份 ID；`qui-update` 也会自动生成 `pre-update-<旧版本>-<时间>.db`。
3. **先面板：** 执行 `qui-update --component panel --version X.Y.Z --yes`，出现 `已更新到 X.Y.Z，服务运行正常` 方为成功（失败自动回滚）。仅升面板时也可由 Owner 在「系统设置 → 系统信息 → 面板更新」完成（见[项目说明书](project-spec.md)第 27.15 节），同样须独立同意并执行升级前后核对。
4. **再逐台 Agent：** 逐台执行 `qui-update --component agent --version X.Y.Z --yes`（建议输出记入日志并检查退出码），或从面板发起网页完整升级；确认在线后再升下一台。
5. **升级后核对：**
   - 面板与节点版本均为 `X.Y.Z`，面板无额外重启；
   - 节点全部在线，修订号与基线一致（升级本身不产生新修订、不回滚）；
   - 面板日志无新增 WARN/ERROR（`journalctl -u proxy-panel --since <时间> -p warning`），节点运行日志 `/var/lib/proxy-agent/logs/agent.log` 无异常；
   - `/etc/proxy-panel/config.yaml` 未变；`/var/lib/proxycontrol-install/` 无残留 `rollback.*`；
   - 有可用凭据时抽样验证一次真实代理请求。
6. **失败处理：** `qui-update` 自动回滚并输出 `更新失败，已恢复到 <旧版本>`。跨迁移降级按[部署与升级](deployment.md)第 5.2 节使用匹配 `pre-update-*.db`，勿手工替换数据库。

## 7. 发布后的文档提交（需 Owner 同意推送）

只改 Markdown，合并为一个提交，推到工作分支与 `main`（补丁版待生产升级完成后一并写齐验证、发布记录与生产升级）：

- `docs/releases/release-notes-X.Y.Z.md`：新增与改进、修复、迁移、验证（发布提交与耗时、GitHub `check`、实机测试）、发布记录（tag → SHA、release 运行）、生产升级（顺序、恢复点、核对结果与未覆盖项）；如实记录偶发失败与未验证范围。
- `docs/changelog.md`：将顶部“未发布”更新为版本号与日期。
- [docs/project-spec.md](project-spec.md#当前状态) “当前状态”：更新最新正式版、tag 与发布迁移头；生产状态、最近核实日期与恢复点只更新到 [docs/operations.md「当前生产环境」](operations.md#当前生产环境)。
- `README.md`、`docs/README.md`：同步最新版本号与发布说明链接。
- 清理其他文档中过期的“未发布”或旧迁移头措辞。

## 8. 发布检查清单

- [ ] 核对待提交文件、版本、迁移和授权，快进推送 main。
- [ ] 在 main 上输入版本并勾选 Publish，运行一次 Check。
- [ ] 核对 check、cores、release 结果及标签、附件，记录运行链接。
- [ ] 按授权同步文档。仅在另行授权后升级生产。
