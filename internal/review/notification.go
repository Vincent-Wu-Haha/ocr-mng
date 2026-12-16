package review

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jo3qma/ocr-mng/internal/feishu"
	"github.com/jo3qma/ocr-mng/internal/githost"
	"github.com/jo3qma/ocr-mng/internal/ocr"
	"github.com/jo3qma/ocr-mng/internal/store"
)

func expandMessage(run store.ReviewRun, host store.GitHost, published *ocr.Result) *strings.Replacer {
	route := "pulls"
	if host.Kind == "github" {
		route = "pull"
	}
	link := fmt.Sprintf("%s/%s/%s/%s/%d", strings.TrimRight(host.WebBaseURL, "/"), url.PathEscape(run.RepoOwner), url.PathEscape(run.RepoName), route, run.PRNumber)
	var reason, resultText string
	if run.Status == "failed" {
		reason = runFailureReason(run)
		resultText = fmt.Sprintf("审查失败，%s（运行 #%d）。", reason, run.ID)
	}
	state, count, summary := "审查失败", "—", ""
	if run.Status == store.RunSkipped {
		state = "已跳过审查"
		reason = run.ErrorMessage
		resultText = fmt.Sprintf("%s（运行 #%d）", reason, run.ID)
	}
	if run.Status == "success" {
		state = "审查完成"
		resultText = "审查完成，但结果不完整，请人工核对。"
		result := published
		if result == nil {
			var raw ocr.Result
			if data, err := os.ReadFile(run.OCROutputPath); err == nil && json.Unmarshal(data, &raw) == nil {
				result = &raw
			}
		}
		if result != nil {
			count = fmt.Sprint(len(result.Comments))
			summary = fmt.Sprintf("，发现 %d 个问题", len(result.Comments))
			switch {
			case len(result.Comments) > 0:
				resultText = fmt.Sprintf("AI 审查提示 %d 个问题，请核实。", len(result.Comments))
			case result.Status == "complete" && IsCleanZeroFinding(*result) &&
				result.Summary.FilesReviewed != nil && *result.Summary.FilesReviewed > 0 &&
				result.Summary.Comments != nil && *result.Summary.Comments == 0 &&
				(result.Summary.BudgetExceeded == nil || !*result.Summary.BudgetExceeded):
				resultText = "本次 AI 审查未发现问题，可以合入代码。"
			default:
				count, summary = "—", "，请人工核对审查范围"
			}
		}
	}
	return strings.NewReplacer("{result}", resultText, "{reason}", reason, "{run}", fmt.Sprint(run.ID), "{repo}", run.RepoDisplay(), "{pr}", fmt.Sprint(run.PRNumber), "{status}", state, "{link}", link, "{count}", count, "{summary}", summary)
}

func runFailureReason(run store.ReviewRun) string {
	message := run.ErrorMessage
	isOCR := strings.HasPrefix(message, "incomplete automatic review") || strings.HasPrefix(message, "ocr review")
	if !isOCR || message == "ocr review: budget exceeded" || run.OCROutputPath == "" {
		return failureReason(message)
	}
	var result ocr.Result
	data, err := os.ReadFile(run.OCROutputPath)
	if err != nil || json.Unmarshal(data, &result) != nil {
		return failureReason(message)
	}
	// A partial review may explain the failure only in a warning. Keep each
	// diagnosis paired with its own HTTP status, even across multiple files.
	for _, w := range result.Warnings.Actionable() {
		if cause := failureDetail(strings.ToLower(w.Message)); cause != "" {
			return "OCR 审查时" + cause
		}
	}
	if cause := failureDetail(strings.ToLower(result.Message)); cause != "" {
		return "OCR 审查时" + cause
	}
	// On total failure the JSON message may contain only a count.
	return failureReason(message)
}

func notificationText(run store.ReviewRun, host store.GitHost) string {
	return expandMessage(run, host, nil).Replace("Open Code Review · {repo} #{pr}\n{result}\n{link}")
}

// OCR reports a successful skip when the diff contains no reviewable files.
func skippedEmptyReview(result *ocr.Result) bool {
	if result == nil || result.Status != "skipped" || len(result.Comments) != 0 || result.HasReviewWarnings() {
		return false
	}
	s := result.Summary
	if s.BudgetExceeded != nil && *s.BudgetExceeded {
		return false
	}
	// The CLI's early exit for unsupported files omits the summary.
	if s.FilesReviewed == nil && s.Comments == nil {
		return result.Message == "No supported files changed."
	}
	return s.FilesReviewed != nil && *s.FilesReviewed == 0 && s.Comments != nil && *s.Comments == 0
}

func (e *Engine) notify(runID int64, sizeSkip *sizeLimitExceeded, published *ocr.Result) error {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	run, err := e.store.GetReviewRun(ctx, runID)
	if err != nil {
		return err
	}
	if run.Status == "success" && skippedEmptyReview(published) {
		return nil
	}
	if run.Status == store.RunSkipped && sizeSkip != nil {
		// Only the locally counted, numeric size notice may leave a skipped run.
		run.ErrorMessage = sizeSkip.Error()
	} else if run.Status != "success" && run.Status != "failed" {
		return nil
	}
	hook, err := e.store.Feishu(ctx, run.RepoID)
	if err != nil || (hook.URL == "" && hook.Route == nil) {
		return err
	}
	repo, err := e.store.GetRepo(ctx, run.RepoID)
	if err != nil {
		return err
	}
	host, err := e.store.GetGitHost(ctx, repo.GitHostID)
	if err != nil {
		return err
	}
	if r := hook.Route; r != nil {
		if !r.Enabled || (run.Status == "success" && !r.OnSuccess) || (run.Status == "failed" && !r.OnFailure) {
			return nil
		}
		app, err := e.store.FeishuApp(ctx)
		if err != nil {
			return err
		}
		var findings feishu.Findings
		if run.Status == "success" && r.ArchitectureMemberID != "" {
			if published == nil {
				// Successful auto-review with only duplicate findings.
				return nil
			}
			if count := serverArchitectureCount(published); count > 0 {
				findings = feishu.Findings{Architecture: count, Ordinary: len(published.Comments) - count}
			}
		}
		var email string
		if r.ByAuthor && (findings.Architecture == 0 || findings.Ordinary > 0) {
			if pat, err := e.store.RepoPAT(ctx, repo.ID); err == nil {
				lookup, cancel := context.WithTimeout(ctx, 5*time.Second)
				client := githost.New(host.Kind, host.APIBaseURL, host.WebBaseURL)
				email, _ = client.CommitAuthorEmail(lookup, pat, repo.Owner, repo.Name, run.HeadSHA)
				cancel()
			}
		}
		if r.ArchitectureMemberID == "" {
			published = nil
		}
		vars := expandMessage(run, host, published)
		message := r.Message
		if run.Status == store.RunSkipped {
			r.Thread = false
		}
		if (run.Status == "failed" || run.Status == store.RunSkipped) && !strings.Contains(message, "{result}") && !strings.Contains(message, "{reason}") {
			message += "\n{reason}（运行 #{run}）"
		}
		return app.Deliver(ctx, *r, vars.Replace(message), vars.Replace(r.Reply), fmt.Sprintf("%d-%d-%s", run.RepoID, run.ID, run.HeadSHA), email, findings)
	}
	return feishu.Send(ctx, hook.URL, hook.Secret, notificationText(run, host))
}
