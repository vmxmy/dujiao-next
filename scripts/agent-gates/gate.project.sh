#!/usr/bin/env bash
# dujiao-next's heavy gate checks, run by gate.sh from the unit worktree root.
# GATE_CHANGED = changed paths, one per line. Print "== <step>" before each step.
# 本脚本在 agent-gate-heavy.flock 持有期间运行：不要在这里调用 gate.sh / gate.test.sh / orca-factory selftest（它们会再调 gate.sh，
# 嵌套抢同一把锁，空等 30 分钟）。这类检查写进 spec 的 CHECK（gate.sh 第 5 步，锁已释放）。
# 本机跑不了的三项由 PR 的必需检查兜底：安装器测试要 sudo（ci.yml installer 作业），fullstack 嵌入构建与 goreleaser check（fullstack、release-config 作业）。
set -Eeuo pipefail

go_changed=0 admin_changed=0 user_changed=0 installer_changed=0
while IFS= read -r f; do
  case "$f" in
    scripts/agent-gates/*|*.md|"") ;;
    frontend/admin/*) admin_changed=1 ;;
    frontend/user/*) user_changed=1 ;;
    scripts/dujiao-next-manager.sh|scripts/tests/*) installer_changed=1 ;;
    *) go_changed=1 ;;   # Go 源码、go.mod/go.sum、配置样例、Dockerfile、.github 等一律跑 Go 全量，CI api 作业同样不分路径
  esac
done <<< "${GATE_CHANGED:-}"

if (( go_changed )); then
  echo "== typecheck"    # 依据：ci.yml api 作业 go build ./cmd/server；这里编译全部包
  go build ./...

  echo "== lint"         # 依据：ci.yml api 作业的 gofmt 检查（用 git ls-files 限定范围，避开 frontend/*/node_modules）与 go vet ./...；AGENTS.md「Go 代码必须 gofmt，并通过 go vet」
  unformatted="$(gofmt -l $(git ls-files '*.go'))"
  if [[ -n "$unformatted" ]]; then
    printf 'gofmt 未格式化：\n%s\n' "$unformatted" >&2
    exit 1
  fi
  go vet ./...

  echo "== test"         # 依据：ci.yml api 作业 go test ./...；包含 internal/architecture 分层守卫与 rbac_coverage_test.go；本机全量约 21 秒
  go test ./...
fi

# 依据：AGENTS.md「包管理器只用 pnpm 10.34.3（corepack enable）」「不要用 pnpm --dir X，一律 cd 进目录执行」；本机 PATH 上的 pnpm 是 10.33.1，所以经 corepack 取 packageManager 指定的版本
if (( admin_changed )); then
  echo "== admin"        # 依据：ci.yml fullstack 作业与 AGENTS.md 交付前验证：pnpm run test 与 build（build 以 vue-tsc -b 开头，同时做类型检查）
  (cd frontend/admin && corepack pnpm run test && corepack pnpm run build)
fi

if (( user_changed )); then
  echo "== user"         # 依据：同上，frontend/user 的 test 与 build
  (cd frontend/user && corepack pnpm run test && corepack pnpm run build)
fi

if (( installer_changed )); then
  echo "== installer"    # 依据：ci.yml installer 作业的 bash -n 与 shellcheck；安装器测试要 sudo，交给 CI
  bash -n scripts/dujiao-next-manager.sh
  bash -n scripts/tests/dujiao-next-manager_test.sh
  if command -v shellcheck > /dev/null; then
    shellcheck -x -S warning scripts/dujiao-next-manager.sh scripts/tests/dujiao-next-manager_test.sh
  fi
fi
