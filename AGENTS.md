## 维护与发布流程

`Vincent-Wu-Haha/ocr-mng` 的 `main` 是唯一长期维护和生产发布主线。上游为 `JO3QMA/ocr-mng` 的 `master`。先用 `git remote -v` 核对仓库地址。下文使用本项目的远端名称 `personal`（个人仓库）和 `origin`（上游），其他检出目录按地址匹配实际名称。

1. **准备工作树**。检查并保留已有改动，在主检出目录运行 `git switch main` 和 `git pull --ff-only personal main`。从最新 `main` 用 `git worktree add` 创建独立工作树与任务分支，在项目 `.worktree/` 下保留入口。禁止直接修改或推送 `main`。
2. **按任务分支开发**。新功能用 `feature/*`，缺陷修复用 `fix/*`，文档用 `docs/*`。同步上游时运行 `git fetch origin`，检查 `origin/master` 的变化，在独立的 `sync/*` 分支引入所需更新。解决冲突后验证自动增量审查、补审队列、飞书提醒和失败分类，保留本仓库的定制功能。
3. **验证改动**。按 `docs/agents/review-prevention.md` 检查差异，运行 `git diff --check`。代码变更须补充相应测试并通过 `go test ./...`、`go vet ./...` 和 `make lint`。涉及并发时增加 `go test -race ./...`。纯文档变更核对内容、引用及格式即可。
4. **提交并合并 PR**。用 `git push -u personal HEAD` 推送任务分支，明确指定 PR 目标为 `Vincent-Wu-Haha/ocr-mng:main`。说明变更范围、验证结果和迁移影响。检查最终差异与 CI，处理阻塞问题后合并，快进更新本地 `main`。若 CI 未运行，明确说明本地验证情况。除非用户明确要求，不向上游推送或提交 PR。
5. **发布到 Ubuntu**。需要部署时，从个人仓库已合入的 `main` 提交构建，记录提交 SHA。确认没有正在执行的审查，备份数据库并保留可回退版本。部署后检查服务版本、监听、可达性、轮询和日志。纯文档变更无需部署。交付时提供 PR 链接、合并提交、验证结果和部署状态。

## Agent skills

### Issue tracker

For this fork, explicitly target `Vincent-Wu-Haha/ocr-mng` when using GitHub Issues. Pass `-R Vincent-Wu-Haha/ocr-mng` to `gh` instead of inferring the repository from the upstream remote. See `docs/agents/issue-tracker.md` for issue conventions.

### Triage labels

Canonical five-role vocabulary; label strings match role names. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: `CONTEXT.md` at repo root and `docs/adr/`. See `docs/agents/domain.md`.

### Review prevention

Recurring OCR/PR findings to catch at implement time. See `docs/agents/review-prevention.md`.
