package review

import (
	"strings"
	"testing"

	"github.com/jo3qma/ocr-mng/internal/feishu"
	"github.com/jo3qma/ocr-mng/internal/ocr"
	"github.com/jo3qma/ocr-mng/internal/store"
)

func TestServerArchitectureCount(t *testing.T) {
	tagged := ocr.Comment{Content: "「服务端架构·接口」重复入口绕过租户校验"}
	result := ocr.Result{Status: "complete", Comments: []ocr.Comment{
		tagged,
		{Content: "  **「服务端架构·流程」** 重放导致重复写入"},
		{Content: "「服务端架构·数据模型」全局唯一约束与租户范围冲突"},
		{Content: "「架构·接口」客户端问题"},
		{Content: "「服务端架构·接口」"},
		{Content: "不是「服务端架构·流程」问题"},
		{Content: "普通问题", ExistingCode: tagged.Content, Category: tagged.Content, Suggestion: tagged.Content},
	}}
	if got := serverArchitectureCount(&result); got != 3 {
		t.Fatalf("tagged findings = %d", got)
	}
	_, seen := filterNew([]ocr.Comment{tagged}, nil)
	fresh, _ := filterNew([]ocr.Comment{tagged, {Content: "普通新问题"}}, seen)
	result.Comments = fresh
	if serverArchitectureCount(&result) != 0 {
		t.Fatal("repeated finding matched")
	}
	exceeded := true
	for _, r := range []*ocr.Result{
		nil,
		{Status: "partial", Comments: []ocr.Comment{tagged}},
		{Status: "complete", Comments: []ocr.Comment{tagged}, Warnings: ocr.Warnings{{Message: "incomplete"}}},
		{Status: "complete", Comments: []ocr.Comment{tagged}, Summary: ocr.Summary{BudgetExceeded: &exceeded}},
	} {
		if serverArchitectureCount(r) != 0 {
			t.Fatal("incomplete review matched")
		}
	}
}

func TestArchitecturePromptOptIn(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(t.TempDir()+"/r.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	host, err := st.CreateGitHost(ctx, store.GitHost{Name: "git", Kind: "gitea", APIBaseURL: "https://example.org/api/v1", WebBaseURL: "https://example.org"}, "")
	if err != nil {
		t.Fatal(err)
	}
	id, err := st.CreateRepo(ctx, store.Repo{GitHostID: host, Owner: "team", Name: "app", OCRRequirement: "original", DefaultBranch: "main", TriggerLabel: store.AutoTrigger, CommentMode: "comment"}, "")
	if err != nil {
		t.Fatal(err)
	}
	repo, err := st.GetRepo(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	e := Engine{store: st}
	for _, r := range []feishu.Route{
		{Enabled: true, OnSuccess: true},
		{Enabled: false, OnSuccess: true, ArchitectureMemberID: "ou_private"},
		{Enabled: true, OnFailure: true, ArchitectureMemberID: "ou_private"},
		{Enabled: true, OnSuccess: true, ArchitectureMemberID: "ou_private"},
	} {
		if err := st.SaveFeishu(ctx, id, store.FeishuHook{Route: &r}); err != nil {
			t.Fatal(err)
		}
		got := e.reviewRequirement(ctx, repo)
		if r.Enabled && r.OnSuccess && r.ArchitectureMemberID != "" {
			if !strings.HasPrefix(got, "original") || !strings.Contains(got, "「服务端架构·接口」") || strings.Contains(got, "ou_private") {
				t.Fatal(got)
			}
		} else if got != "original" {
			t.Fatal(got)
		}
	}
}
