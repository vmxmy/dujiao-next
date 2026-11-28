# dujiao-next 的项目规则

通用流程见 `COORDINATOR.md`；本文件只写本仓库特有的 lane 判据与合并上线规矩。参数在 `agent-graph.env`，重型检查在 `gate.project.sh`，工人约束写在 `roles/local-worker.md`。仓库自己的规则以根目录 `AGENTS.md` 为准。

本仓库是 `dujiao-next/dujiao-next` 的 fork，流水线只在 fork（`vmxmy/dujiao-next`）上开 PR、合并，不向上游开 PR。

## Lane 判据

判定在 `agent-graph.env`：`AGENT_LANE2_GLOBS` 命中 → lane 2，`AGENT_LANE3_GLOBS` 命中 → lane 3（gate 直接判红），`scripts/agent-gates/*` 在 `gate.sh` 里硬编码为 lane 2；其余 lane 1。以 env 里的 glob 为准，gate 输出的 `LANE` 行就是结论。下表仅为展示用说明，改判据改 env，不改表。

| Lane | 本仓库的路径 / 操作 |
| --- | --- |
| 1 可逆·局部 | `internal/modules/<模块>/` 的业务代码（支付、钱包、身份、接口凭证除外）、`internal/workflows/`、`frontend/admin/src/` 与 `frontend/user/src/` 的页面与组件、i18n 文案、文档；几十行、有可写的定向测试断言。依据：AGENTS.md「项目速览」的模块化单体布局 |
| 2 可逆·宽（`AGENT_LANE2_GLOBS`） | CI（`.github/*`）；依赖清单（`go.mod`、`go.sum`、`frontend/*/package.json`、`frontend/*/pnpm-lock.yaml`）；构建与发布配置（`Dockerfile`、`.dockerignore`、`.goreleaser.yaml`、`config.yml.example`、`.gitignore`）；agent 配置（`AGENTS.md`、`CLAUDE.md`、`.claude/*`、`.codex/*`、`.agents/*`）；安装器（`scripts/dujiao-next-manager.sh`、`scripts/tests/*`）；分层守卫 `internal/architecture/*`（AGENTS.md：测试失败时修代码，不改守卫放行）；后台 RBAC `internal/authz/*` 与 `rbac_coverage_test.go`；数据库迁移 `internal/bootstrap/database/migrations/*`；配置解析 `internal/config/*`；加密 `internal/crypto/*`；自更新 `internal/selfupdate/*`；保留路由前缀 `internal/web/handler.go`；资金与身份路径 `internal/modules/{payment,wallet,identity,apicredential}/*`（AGENTS.md「安全与数据」：支付回调、金额、钱包余额要格外谨慎）。依据：ONBOARD 第 1 步 lane 2 最低集合与 AGENTS.md 硬性规则 |
| 3 不可逆（`AGENT_LANE3_GLOBS` + 操作） | 文件：`.env*`、`*/.env*`、`config.yml`、`db/*`、`uploads/*`、`*secrets*`、发布工作流 `.github/workflows/release.yml`（打 tag 即发布 GitHub Release，`contents: write`）。依据：`.gitignore` 与 AGENTS.md「不要提交 config.yml、.env、db/、uploads/」。操作（不经文件，靠流程禁止）：推 tag 或发布 Release、对真实数据库执行迁移、写入 secret、远程删除、push main / force push、向上游仓库开 PR |

## 外部契约

- 录制样本目录：无。仓库没有提交真实录制的外部输出样本（`find . -name testdata` 无结果）。
- 解析外部系统输出的代码集中在 `internal/modules/payment`（支付网关回调）、`internal/upstream` 与 `internal/modules/upstreamapi`（上游对接）、`internal/modules/telegram` 与 `internal/telegramidentity`（Telegram）。改这些代码时，审查员按 `roles/reviewer.md` 要求真实样本；拿不到真实样本的改动在 PR 正文写明，交 resolver 复核。

## 合并与上线

- lane 1 合并策略：coordinator 自合（squash，ONBOARD 默认）。lane 2 交 resolver 复核（`AGENT_LANE2_AUTOMERGE=0`）。
- 无自动部署：`AGENT_DEPLOY_WORKFLOW`、`AGENT_SMOKE_CMD` 留空，跳过上线步。合并前 `behind_by > 0` 必须 rebase 并重跑 CI。
- main 的 Ruleset 要求 `ci.yml` 的四个作业通过：Verify installer、Verify API、Verify release config、Verify fullstack build。gate 本机跑不了安装器测试（要 sudo）、fullstack 嵌入构建和 goreleaser check，由这三个作业兜底。
- 同步上游：上游远端在本机检出名为 `source`（不能叫 `upstream`，否则 Orca 把本仓库认成上游项目）。同步上游是人做的事，用 PR 合进 fork 的 main，不由流水线自动做。
