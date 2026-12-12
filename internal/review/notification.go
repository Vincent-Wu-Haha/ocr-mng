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
	"github.com/jo3qma/ocr-mng/internal/ocr"
	"github.com/jo3qma/ocr-mng/internal/store"
)

func expandMessage(run store.ReviewRun, host store.GitHost) *strings.Replacer {
	route := "pulls"
	if host.Kind == "github" {
		route = "pull"
	}
	link := fmt.Sprintf("%s/%s/%s/%s/%d", strings.TrimRight(host.WebBaseURL, "/"), url.PathEscape(run.RepoOwner), url.PathEscape(run.RepoName), route, run.PRNumber)
	state, count, summary := "审查失败", "—", ""
	if run.Status == "success" {
		state = "审查完成"
		var result ocr.Result
		if data, err := os.ReadFile(run.OCROutputPath); err == nil && json.Unmarshal(data, &result) == nil {
			count = fmt.Sprint(len(result.Comments))
			summary = fmt.Sprintf("，发现 %d 个问题", len(result.Comments))
		}
	}
	return strings.NewReplacer("{repo}", run.RepoDisplay(), "{pr}", fmt.Sprint(run.PRNumber), "{status}", state, "{link}", link, "{count}", count, "{summary}", summary)
}

func notificationText(run store.ReviewRun, host store.GitHost) string {
	return expandMessage(run, host).Replace("Open Code Review · {repo} #{pr}\n{status}{summary}\n{link}")
}

func (e *Engine) notify(runID int64) error {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	run, err := e.store.GetReviewRun(ctx, runID)
	if err != nil {
		return err
	}
	if run.Status != "success" && run.Status != "failed" {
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
		vars := expandMessage(run, host)
		return app.Deliver(ctx, *r, vars.Replace(r.Message), vars.Replace(r.Reply), fmt.Sprintf("%d-%d-%s", run.RepoID, run.ID, run.HeadSHA))
	}
	return feishu.Send(ctx, hook.URL, hook.Secret, notificationText(run, host))
}
