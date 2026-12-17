package feishu

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

type App struct {
	ID, Secret string
	// AuthorIDs is stored with the encrypted credentials and scoped to this app.
	AuthorIDs map[string]string `json:",omitempty"`
}

type Route struct {
	AppID, ChatID, MemberID                         string
	ArchitectureMemberID                            string `json:",omitempty"`
	ReviewerID                                      string `json:",omitempty"`
	SecondReviewerID                                string `json:",omitempty"`
	Enabled, OnSuccess, OnFailure, Thread, ByAuthor bool
	Message, Reply                                  string
}

type Choice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

var (
	validApp     = regexp.MustCompile(`^cli_[a-zA-Z0-9_-]+$`)
	validChat    = regexp.MustCompile(`^oc_[a-zA-Z0-9_-]+$`)
	validMember  = regexp.MustCompile(`^ou_[a-zA-Z0-9_-]+$`)
	validMessage = regexp.MustCompile(`^om_[a-zA-Z0-9_-]+$`)
)

const DefaultMessage = "代码审查 · {repo} #{pr}\n{result}\n{link}"
const DefaultReply = "{result}"

func (r Route) Validate() error {
	if r.ChatID != "" && !validChat.MatchString(r.ChatID) {
		return errors.New("群 ID 应以 oc_ 开头")
	}
	if r.ByAuthor && r.MemberID != "" {
		return errors.New("按提交作者通知时不能同时指定固定成员")
	}
	hasReviewer := r.ReviewerID != "" || r.SecondReviewerID != ""
	if (r.MemberID != "" || r.ArchitectureMemberID != "" || hasReviewer) && r.ChatID == "" {
		return errors.New("指定成员时请选择目标群")
	}
	if r.MemberID != "" && !validMember.MatchString(r.MemberID) {
		return errors.New("成员 Open ID 应以 ou_ 开头")
	}
	if r.ArchitectureMemberID != "" && !validMember.MatchString(r.ArchitectureMemberID) {
		return errors.New("架构负责人 Open ID 应以 ou_ 开头")
	}
	for _, id := range []string{r.ReviewerID, r.SecondReviewerID} {
		if id != "" && !validMember.MatchString(id) {
			return errors.New("仓库负责人 Open ID 应以 ou_ 开头")
		}
	}
	if r.ReviewerID != "" && r.ReviewerID == r.SecondReviewerID {
		return errors.New("两位仓库负责人不能是同一人")
	}
	if !r.OnFailure && !r.OnSuccess && !hasReviewer && r.Enabled {
		return errors.New("请至少选择一种触发条件")
	}
	if r.Enabled && (!validApp.MatchString(r.AppID) || r.ChatID == "") {
		return errors.New("启用前请先配置应用并选择目标群")
	}
	if len(r.Message) > 5000 || len(r.Reply) > 2000 || strings.ContainsAny(r.Message+r.Reply, "<>") {
		return errors.New("文案过长或含有标签，请使用纯文本")
	}
	if strings.TrimSpace(r.Message) == "" || (r.Thread && strings.TrimSpace(r.Reply) == "") {
		return errors.New("请填写群消息和已启用的话题回复文案")
	}
	return nil
}

type client struct {
	http  *http.Client
	token string
}

type response struct {
	Code  *int   `json:"code"`
	Token string `json:"tenant_access_token"`
	Data  struct {
		ID    string `json:"message_id"`
		More  bool   `json:"has_more"`
		Next  string `json:"page_token"`
		Users []struct {
			Email string `json:"email"`
			ID    string `json:"user_id"`
		} `json:"user_list"`
		Items []struct {
			Chat   string `json:"chat_id"`
			Member string `json:"member_id"`
			Name   string `json:"name"`
		} `json:"items"`
	} `json:"data"`
}

func (c *client) call(ctx context.Context, path string, body any) (response, error) {
	var out response
	method := http.MethodGet
	var data io.Reader
	if body != nil {
		method = http.MethodPost
		raw, err := json.Marshal(body)
		if err != nil {
			return out, err
		}
		data = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://open.feishu.cn/open-apis/"+path, data)
	if err != nil {
		return out, errors.New("飞书请求地址异常")
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return out, errors.New("无法连接飞书开放平台")
	}
	defer func() { _ = resp.Body.Close() }()
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&out); err != nil || out.Code == nil {
		return out, fmt.Errorf("飞书响应异常 (HTTP %d)", resp.StatusCode)
	}
	if *out.Code != 0 || resp.StatusCode != 200 {
		return out, fmt.Errorf("飞书错误码 %d (HTTP %d)，请检查应用凭据、权限和群成员关系", *out.Code, resp.StatusCode)
	}
	return out, nil
}

func (a App) login(ctx context.Context) (*client, error) {
	if !validApp.MatchString(a.ID) || a.Secret == "" {
		return nil, errors.New("请先配置飞书应用的 App ID 和 App Secret")
	}
	c := &client{http: &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	out, err := c.call(ctx, "auth/v3/tenant_access_token/internal", map[string]string{"app_id": a.ID, "app_secret": a.Secret})
	if err != nil {
		return nil, err
	}
	if out.Token == "" {
		return nil, errors.New("飞书未返回应用令牌")
	}
	c.token = out.Token
	return c, nil
}

func (a App) Verify(ctx context.Context) error { _, err := a.login(ctx); return err }

func (a App) List(ctx context.Context, chat string) ([]Choice, error) {
	if chat != "" && !validChat.MatchString(chat) {
		return nil, errors.New("群 ID 格式错误")
	}
	c, err := a.login(ctx)
	if err != nil {
		return nil, err
	}
	return c.list(ctx, chat)
}

func (c *client) list(ctx context.Context, chat string) ([]Choice, error) {
	path := "im/v1/chats?page_size=100"
	if chat != "" {
		path = "im/v1/chats/" + chat + "/members?member_id_type=open_id&page_size=100"
	}
	next := ""
	choices := []Choice{}
	for page := 0; page < 100; page++ {
		pathPage := path
		if next != "" {
			pathPage += "&page_token=" + url.QueryEscape(next)
		}
		out, err := c.call(ctx, pathPage, nil)
		if err != nil {
			return nil, err
		}
		for _, item := range out.Data.Items {
			id := item.Chat
			if chat != "" {
				id = item.Member
			}
			if id != "" {
				choices = append(choices, Choice{ID: id, Name: item.Name})
			}
		}
		if !out.Data.More {
			return choices, nil
		}
		if out.Data.Next == "" || out.Data.Next == next {
			break
		}
		next = out.Data.Next
	}
	return nil, errors.New("群或成员列表分页不完整，请手动填写 ID")
}

func (c *client) authorID(ctx context.Context, email string, ids map[string]string) (string, error) {
	if email == "" {
		return "", errors.New("缺少提交作者邮箱")
	}
	id, ok := ids[email]
	if !ok {
		resp, err := c.call(ctx, "contact/v3/users/batch_get_id?user_id_type=open_id", map[string]any{"emails": []string{email}})
		if err != nil {
			return "", err
		}
		users := resp.Data.Users
		if len(users) != 1 || !strings.EqualFold(users[0].Email, email) {
			return "", errAuthorNotMatched
		}
		id = users[0].ID
	}
	if !validMember.MatchString(id) {
		return "", errAuthorInvalid
	}
	return id, nil
}

// Check both recipients against the same membership snapshot. Resolve the
// architecture recipient first so a slow author lookup cannot suppress it.
func (c *client) matchRecipients(ctx context.Context, r *Route, email string, ids map[string]string) error {
	var members []Choice
	var listErr error
	check := func(id, role string) (string, error) {
		if members == nil && listErr == nil {
			members, listErr = c.list(ctx, r.ChatID)
		}
		if listErr != nil {
			return "", listErr
		}
		for _, m := range members {
			if m.ID == id {
				return id, nil
			}
		}
		return "", errors.New(role + "不在目标群")
	}

	var archErr, authorErr error
	if r.ArchitectureMemberID != "" {
		r.ArchitectureMemberID, archErr = check(r.ArchitectureMemberID, "架构负责人")
		if archErr != nil {
			archErr = fmt.Errorf("未能提醒架构负责人: %w", archErr)
		}
	}
	if r.ByAuthor {
		r.MemberID, authorErr = c.authorID(ctx, email, ids)
		if authorErr == nil {
			r.MemberID, authorErr = check(r.MemberID, "提交作者")
		}
		if authorErr != nil {
			authorErr = fmt.Errorf("未能提醒提交作者: %w", authorErr)
			if r.ArchitectureMemberID == "" {
				r.Thread = false
			}
		}
	}
	return errors.Join(archErr, authorErr)
}

// Findings counts only the comments actually published in this review.
type Findings struct {
	Architecture, Ordinary int
}

func (a App) Deliver(ctx context.Context, r Route, root, reply, runKey, email string, findings Findings) error {
	if findings.Architecture <= 0 || r.ArchitectureMemberID == "" {
		findings = Findings{}
		r.ArchitectureMemberID = ""
	} else if findings.Ordinary == 0 {
		// Never redirect an architecture-only alert to the author, even if
		// the architect has left the group or membership lookup fails.
		r.ByAuthor = false
		r.MemberID = ""
	}
	if err := r.Validate(); err != nil {
		return err
	}
	if !r.Enabled || r.AppID != a.ID {
		return errors.New("飞书路由未启用或应用已更换")
	}
	c, err := a.login(ctx)
	if err != nil {
		return err
	}
	var matchErr error
	if r.ByAuthor || r.ArchitectureMemberID != "" {
		matchCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
		matchErr = c.matchRecipients(matchCtx, &r, email, a.AuthorIDs)
		cancel()
	}
	if err := c.deliver(ctx, r, root, reply, runKey, findings); err != nil {
		return err
	}
	if matchErr != nil {
		return fmt.Errorf("已发群消息，%w", matchErr)
	}
	return nil
}

func (c *client) deliver(ctx context.Context, r Route, root, reply, runKey string, findings Findings) error {
	var mention string
	if r.MemberID != "" {
		label := "负责人"
		if r.ByAuthor {
			label = "提交作者"
		}
		mention = `<at user_id="` + r.MemberID + `">` + label + `</at> `
	}
	if findings.Architecture > 0 {
		var lines []string
		if findings.Ordinary > 0 {
			lines = append(lines, mention+fmt.Sprintf("有 %d 条普通问题，请核实。", findings.Ordinary))
		}
		var architect string
		if r.ArchitectureMemberID != "" && r.ArchitectureMemberID != r.MemberID {
			architect = `<at user_id="` + r.ArchitectureMemberID + `">架构负责人</at> `
		}
		lines = append(lines, architect+fmt.Sprintf("有 %d 条服务端架构问题，请核实。", findings.Architecture))
		reply = strings.Join(lines, "\n")
		if !r.Thread {
			root += "\n" + reply
		}
	} else if r.Thread {
		reply = mention + reply
	} else {
		root = mention + root
	}
	body := func(text, kind string) map[string]any {
		content, _ := json.Marshal(map[string]string{"text": text})
		digest := sha256.Sum256([]byte(runKey + "|" + r.ChatID + "|" + kind))
		return map[string]any{"msg_type": "text", "content": string(content), "uuid": fmt.Sprintf("%x", digest[:16])}
	}
	post := body(root, "root")
	post["receive_id"] = r.ChatID
	sent, err := c.call(ctx, "im/v1/messages?receive_id_type=chat_id", post)
	if err != nil {
		return fmt.Errorf("群消息未发送成功，%w", err)
	}
	if !r.Thread {
		return nil
	}
	if !validMessage.MatchString(sent.Data.ID) {
		return errors.New("群消息已发送，但缺少可用的消息 ID，无法回复话题")
	}
	followup := body(reply, "reply")
	followup["reply_in_thread"] = true
	_, err = c.call(ctx, "im/v1/messages/"+sent.Data.ID+"/reply", followup)
	if err != nil {
		return fmt.Errorf("群消息已发送，话题回复失败，%w", err)
	}
	return nil
}

// SendReviewToAuthor posts one group message with a verified mention. Never
// broadcast human comments if the author cannot be matched to a group member.
func (a App) SendReviewToAuthor(ctx context.Context, r Route, email, text, key string) error {
	if !r.Enabled || !r.ByAuthor || r.AppID != a.ID || !validChat.MatchString(r.ChatID) {
		return errors.New("未启用按提交作者通知")
	}
	c, err := a.login(ctx)
	if err != nil {
		return err
	}
	r.ArchitectureMemberID = ""
	if err := c.matchRecipients(ctx, &r, email, a.AuthorIDs); err != nil {
		return err
	}
	r.Thread = false
	return c.deliver(ctx, r, text, "", key, Findings{})
}
