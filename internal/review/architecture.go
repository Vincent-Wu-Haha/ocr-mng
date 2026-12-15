package review

import (
	"context"
	"strings"

	"github.com/jo3qma/ocr-mng/internal/ocr"
	"github.com/jo3qma/ocr-mng/internal/store"
)

const architectureTagRule = "服务端架构标注：仅对有代码证据的服务端架构缺陷（包括数据库、服务端接口契约和后台业务流程），将通用架构标签替换为「服务端架构·数据模型」「服务端架构·接口」或「服务端架构·流程」之一，放在评论正文最开头。前端或移动端调用、普通实现问题、纯部署变更和无法确认属于服务端的问题均不使用这些标签。"

func (e *Engine) reviewRequirement(ctx context.Context, repo store.RepoView) string {
	req := repo.OCRRequirement
	hook, err := e.store.Feishu(ctx, repo.ID)
	if err != nil {
		e.log.Warn("cannot load architecture notification settings", "repo_id", repo.ID, "err", err)
		return req
	}
	if r := hook.Route; r != nil && r.Enabled && r.OnSuccess && r.ArchitectureMemberID != "" {
		req = strings.TrimSpace(req + "\n\n" + architectureTagRule)
	}
	return req
}

// Never route on a PR description, quoted code, free-form category or suggestion.
func serverArchitectureCount(published *ocr.Result) int {
	if published == nil || published.Status != "complete" || published.HasReviewWarnings() ||
		(published.Summary.BudgetExceeded != nil && *published.Summary.BudgetExceeded) {
		return 0
	}
	n := 0
	for _, comment := range published.Comments {
		content := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(comment.Content), "**"))
		for _, prefix := range []string{"「服务端架构·数据模型」", "「服务端架构·接口」", "「服务端架构·流程」"} {
			if body, ok := strings.CutPrefix(content, prefix); ok && strings.Trim(body, "* ：:\t\r\n") != "" {
				n++
				break
			}
		}
	}
	return n
}
