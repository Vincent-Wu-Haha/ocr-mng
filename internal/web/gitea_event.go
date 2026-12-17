package web

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/jo3qma/ocr-mng/internal/store"
)

type giteaUser struct {
	Login string
	Type  string
	IsBot bool `json:"is_bot"`
}

type giteaEvent struct {
	Action        string
	Before, After string
	Sender        giteaUser
	Repository    struct {
		FullName string `json:"full_name"`
	}
	IsPull bool `json:"is_pull"`
	Issue  struct {
		Number int
		Pull   *struct{} `json:"pull_request"`
	}
	Pull struct {
		Number int
		State  string
		Merged bool
		Head   struct{ SHA string }
	} `json:"pull_request"`
	Comment struct {
		ID   int64
		Body string
		User giteaUser
	}
	Review struct{ Type, Content string }
}

type reviewNotice struct {
	requestReview                            bool
	number                                   int
	sha, reviewer, body, action, key, anchor string
}

// Gitea's legacy X-Gitea-Event collapses PR comments into issue_comment
// and can call a review pull_request_comment. Check the signed action too.
func (e giteaEvent) notice(event string, raw []byte, ignore []string) (reviewNotice, bool) {
	var out reviewNotice
	sender := e.Sender
	if sender.Login == "" || sender.IsBot || strings.EqualFold(sender.Type, "bot") {
		return out, false
	}
	for _, name := range ignore {
		if strings.EqualFold(strings.TrimSpace(name), sender.Login) {
			return out, false
		}
	}
	out.number = e.Pull.Number
	out.sha = e.Pull.Head.SHA
	out.reviewer = sender.Login
	switch e.Action {
	case "opened", "synchronized":
		if (event != "pull_request" && event != "pull_request_sync") || e.Pull.Merged || e.Pull.State != "open" {
			return out, false
		}
		if e.Action == "synchronized" {
			// A second push can already have moved the head at serialization time.
			if e.After != "" {
				out.sha = e.After
			}
			if strings.EqualFold(e.Before, out.sha) {
				return out, false
			}
		}
		if len(out.sha) != 40 && len(out.sha) != 64 {
			return out, false
		}
		if _, err := hex.DecodeString(out.sha); err != nil || strings.Trim(out.sha, "0") == "" {
			return out, false
		}
		out.sha = strings.ToLower(out.sha)
		out.requestReview = true
		out.key = fmt.Sprintf("request:%d:%s", out.number, out.sha)
	case "created":
		if event != "pull_request_comment" && event != "issue_comment" {
			return out, false
		}
		if out.number == 0 && (e.IsPull || e.Issue.Pull != nil) {
			out.number = e.Issue.Number
		}
		if e.Comment.ID <= 0 || strings.TrimSpace(e.Comment.Body) == "" || (e.Comment.User.Login != "" && !strings.EqualFold(e.Comment.User.Login, sender.Login)) {
			return out, false
		}
		out.action = "发表了评论"
		out.body = e.Comment.Body
		out.anchor = fmt.Sprintf("#issuecomment-%d", e.Comment.ID)
		out.key = fmt.Sprintf("comment:%d", e.Comment.ID)
	case "reviewed":
		switch event {
		case "pull_request_review", "pull_request_review_approved", "pull_request_review_rejected", "pull_request_review_comment", "pull_request_approved", "pull_request_rejected", "pull_request_comment":
		default:
			return out, false
		}
		switch strings.TrimPrefix(e.Review.Type, "pull_request_review_") {
		case "approved":
			out.action = "已批准"
		case "rejected":
			out.action = "请求修改"
		case "comment", "commented":
			out.action = "提交了审查意见"
		default:
			return out, false
		}
		out.body = e.Review.Content
		// Review payloads have no review ID. A redelivery has a fresh delivery
		// header, but the same signed bytes.
		out.key = fmt.Sprintf("review:%x", sha256.Sum256(raw))
	default:
		return out, false
	}
	return out, out.number > 0
}

func (c reviewNotice) message(host store.GitHost, repo store.RepoView) string {
	link := FormatPullRequestURL(host.WebBaseURL, host.Kind, repo.Owner, repo.Name, c.number) + c.anchor
	body := strings.TrimSpace(c.body)
	if body == "" {
		body = "请打开 PR 查看审查详情。"
	}
	if runes := []rune(body); len(runes) > 1500 {
		body = string(runes[:1500]) + "…（完整内容见 PR）"
	}
	// Do not let comment text introduce Feishu mention tags.
	plain := strings.NewReplacer("<", "＜", ">", "＞")
	return fmt.Sprintf("人工审查 · %s/%s #%d\n%s %s\n%s\n%s", repo.Owner, repo.Name, c.number, plain.Replace(c.reviewer), c.action, plain.Replace(body), link)
}

func (c reviewNotice) requestMessage(host store.GitHost, repo store.RepoView, title, author string) string {
	link := FormatPullRequestURL(host.WebBaseURL, host.Kind, repo.Owner, repo.Name, c.number)
	title = strings.Join(strings.Fields(title), " ")
	if chars := []rune(title); len(chars) > 200 {
		title = string(chars[:200]) + "…"
	}
	if author != "" {
		author = " · 提交作者 " + author
	}
	text := fmt.Sprintf("请审查代码 · %s/%s #%d\n%s\n提交 %.10s%s\n%s", repo.Owner, repo.Name, c.number, title, c.sha, author, link)
	return strings.NewReplacer("<", "＜", ">", "＞").Replace(text)
}
