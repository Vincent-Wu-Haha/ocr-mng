package review

import (
	"github.com/jo3qma/ocr-mng/internal/ocr"
	"github.com/jo3qma/ocr-mng/internal/store"
	"os"
	"strings"
	"testing"
)

func TestFilterPublished(t *testing.T) {
	c := ocr.Comment{FilePath: "f", Content: "message", ExistingCode: "code", StartLine: 2}
	got, seen := filterNew([]ocr.Comment{c, c}, nil)
	if len(got) != 1 {
		t.Fatal(got)
	}
	c.StartLine = 12
	next := c
	next.Content = "different issue"
	got, _ = filterNew([]ocr.Comment{c, next}, seen)
	if len(got) != 1 || got[0].Content != next.Content {
		t.Fatal(got)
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
