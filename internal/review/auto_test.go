package review

import (
	"github.com/jo3qma/ocr-mng/internal/store"
	"os"
	"strings"
	"testing"

	"github.com/jo3qma/ocr-mng/internal/ocr"
)

func TestFilterPublished(t *testing.T) {
	c := ocr.Comment{FilePath: "f", Content: "message", ExistingCode: "code", StartLine: 2}
	got, seen := filterNew([]ocr.Comment{c, c}, nil)
	if len(got) != 1 {
		t.Fatal(got)
	}
	c.StartLine = 12
	next := ocr.Comment{FilePath: "f", Content: "different issue", ExistingCode: "code", StartLine: 12}
	got, _ = filterNew([]ocr.Comment{c, next}, seen)
	if len(got) != 1 || got[0].Content != next.Content {
		t.Fatal(got)
	}
	sameAnchor := ocr.Comment{FilePath: "f", ExistingCode: "snippet", StartLine: 1, Content: "a"}
	otherLine := ocr.Comment{FilePath: "f", ExistingCode: "snippet", StartLine: 9, Content: "b"}
	got, _ = filterNew([]ocr.Comment{sameAnchor, otherLine}, nil)
	if len(got) != 2 {
		t.Fatal(got)
	}
}

func TestAutoReviewKindLabel(t *testing.T) {
	if autoReviewKindLabel("Chinese", true) != "增量审查" || autoReviewKindLabel("Chinese", false) != "完整审查" || !strings.Contains(autoNoNewIssuesMessage("Chinese"), "未发现新问题") {
		t.Fatal("Chinese review labels")
	}

	if autoReviewKindLabel("English", true) != "Incremental review" {
		t.Fatal()
	}
	if autoReviewKindLabel("Japanese", true) != "差分レビュー" {
		t.Fatal()
	}
}

func TestNotificationRedaction(t *testing.T) {
	r := store.ReviewRun{Status: "success", ErrorMessage: "private", RepoOwner: "org", RepoName: "app", PRNumber: 8, OCROutputPath: t.TempDir() + "/out.json"}
	if err := os.WriteFile(r.OCROutputPath, []byte(`{"comments":[{"content":"private"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	h := store.GitHost{Kind: "gitea", WebBaseURL: "https://example.org/git"}
	for _, status := range []string{"success", "failed"} {
		r.Status = status
		s := notificationText(r, h)
		if !strings.Contains(s, "/git/org/app/pulls/8") || strings.Contains(s, "private") || (status == "success" && !strings.Contains(s, "1 个问题")) || (status == "failed" && !strings.Contains(s, "失败")) {
			t.Fatal(s)
		}
	}
}
