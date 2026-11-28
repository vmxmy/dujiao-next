# 项目 worker 附加约束：dujiao-next

本文件追加在 `roles/worker.md` 之后进入每份 task spec。仓库根目录 `AGENTS.md` 的硬性规则同样适用。

## Owns（追加）

- Go 定向测试用 `go test ./internal/modules/<模块>/...` 或改动包的路径；交付前跑 `go vet ./...` 与 `gofmt -l $(git ls-files '*.go')`（应无输出）。依据：AGENTS.md「交付前验证」、ci.yml api 作业。
- 前端一律 `cd frontend/admin` 或 `cd frontend/user` 后用 `corepack pnpm run test`、`corepack pnpm run build`（build 以 `vue-tsc -b` 开头，同时做类型检查）。依据：AGENTS.md 前端第 5 条（pnpm 10.34.3）；本机 PATH 上的 `pnpm` 是 10.33.1，`corepack pnpm` 才取 `packageManager` 指定的版本。
- 新增、删除、重命名 `/api/v1/admin/...` 路由时，同一提交更新 `internal/authz/bootstrap.go` 的 `BuiltinRoleSeeds()`。依据：AGENTS.md 后端第 3 条，`rbac_coverage_test.go` 会校验。
- 用户可见文案三语（`zh-CN`、`zh-TW`、`en-US`）同时补齐。依据：AGENTS.md 后端第 4 条、前端第 1 条。

## Does Not Own（追加）

- 不用 `pnpm --dir X`，也不用 PATH 上的裸 `pnpm`，会选错版本。依据：AGENTS.md 前端第 5 条。
- 不改 `internal/architecture/` 的分层测试来放行违规，修代码。依据：AGENTS.md 后端第 1 条。
- 事务闭包内不经全局 DB 读写，不在事务内发外部 HTTP 请求。依据：AGENTS.md 后端第 2 条（SQLite 写连接 `MaxOpenConns=1`，事务内写全局 DB 会永久卡死）。
- 不提交 `config.yml`、`.env`、`db/`、`uploads/`、`logs/` 和任何构建产物（`frontend/*/dist/`、`internal/web/dist/`、根目录二进制）。依据：AGENTS.md「交付前验证」「安全与数据」。
- 不向上游仓库 `dujiao-next/dujiao-next` 推分支或开 PR；本仓库的 origin 是 fork。依据：COORDINATOR.project.md。

## Verification（追加）

- 改动涉及 `internal/web/` 或 embed 时，在 worker_done 里写明 fullstack 嵌入构建交给 CI 的 Verify fullstack build 作业。依据：AGENTS.md「交付前验证」、ci.yml fullstack 作业。

## Handoff（追加）

- 本流水线的 task spec 就是 AGENTS.md「Git 提交」里说的人类要求：按 `roles/worker.md` 提交并推送单元分支。提交信息遵守 AGENTS.md：一行 subject、祈使语气、带 `feat:`/`fix:` 等前缀，不加任何 AI 署名行。
