package feishu

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

var (
	errAuthorNotMatched = errors.New("邮箱未唯一匹配")
	errAuthorInvalid    = errors.New("未找到有效成员")
)

// RequestReview sends a single private message to the configured reviewer.
// When the commit author is the reviewer, the event succeeds without sending.
func (a App) RequestReview(ctx context.Context, r Route, reviewerID, authorEmail, text, key string) (bool, error) {
	if !r.Enabled || r.AppID != a.ID || !validChat.MatchString(r.ChatID) ||
		!validMember.MatchString(reviewerID) || (reviewerID != r.ReviewerID && reviewerID != r.SecondReviewerID) {
		return false, errors.New("请先启用飞书通知并配置仓库负责人")
	}
	c, err := a.login(ctx)
	if err != nil {
		return false, err
	}
	if email := strings.ToLower(strings.TrimSpace(authorEmail)); email != "" {
		authorID, err := c.authorID(ctx, email, a.AuthorIDs)
		// An unknown author does not change the recipient. A failed lookup
		// must be retried instead of treating a potential self-review as new.
		if err != nil && !errors.Is(err, errAuthorNotMatched) && !errors.Is(err, errAuthorInvalid) {
			return false, err
		}
		if authorID == reviewerID {
			return false, nil
		}
	}
	members, err := c.list(ctx, r.ChatID)
	if err != nil {
		return false, err
	}
	if !slices.ContainsFunc(members, func(m Choice) bool { return m.ID == reviewerID }) {
		return false, errors.New("仓库负责人不在目标群")
	}
	content, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		return false, err
	}
	digest := sha256.Sum256([]byte("review-request|" + key + "|" + reviewerID))
	_, err = c.call(ctx, "im/v1/messages?receive_id_type=open_id", map[string]string{
		"receive_id": reviewerID, "msg_type": "text", "content": string(content), "uuid": fmt.Sprintf("%x", digest[:16]),
	})
	if err != nil {
		return false, fmt.Errorf("仓库负责人私聊发送失败，%w", err)
	}
	return true, nil
}
