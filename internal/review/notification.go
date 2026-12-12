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

func notificationText(run store.ReviewRun, host store.GitHost) string {
	route := "pulls"
	if host.Kind == "github" {
		route = "pull"
	}
	link := fmt.Sprintf("%s/%s/%s/%s/%d", strings.TrimRight(host.WebBaseURL, "/"), url.PathEscape(run.RepoOwner), url.PathEscape(run.RepoName), route, run.PRNumber)
	state := "审查失败"
	if run.Status == "success" {
		state = "审查完成"
		var result ocr.Result
		if data, err := os.ReadFile(run.OCROutputPath); err == nil && json.Unmarshal(data, &result) == nil {
			state += fmt.Sprintf("，发现 %d 个问题", len(result.Comments))
		}
	}
	return fmt.Sprintf("Open Code Review · %s #%d\n%s\n%s", run.RepoDisplay(), run.PRNumber, state, link)
}

func (e *Engine) notify(runID int64) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	run, err := e.store.GetReviewRun(ctx, runID)
	if err != nil {
		return err
	}
	if run.Status != "success" && run.Status != "failed" {
		return nil
	}
	hook, err := e.store.Feishu(ctx, run.RepoID)
	if err != nil || hook.URL == "" {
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
	return feishu.Send(ctx, hook.URL, hook.Secret, notificationText(run, host))
}
