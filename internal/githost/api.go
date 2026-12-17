package githost

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"
)

var httpClient = &http.Client{Timeout: 60 * time.Second}

var (
	ErrPullMerged = errors.New("pull request merged")
	ErrPullClosed = errors.New("pull request closed")
)

type PullRequest struct {
	Draft     bool
	UpdatedAt time.Time
	Number    int
	Title     string
	Body      string
	BaseRef   string
	HeadSHA   string
	Labels    []string
}

type ReviewComment struct {
	Path      string
	Line      int
	StartLine int
	Body      string
}

type Client struct {
	kind       string
	apiBase    string
	webBase    string
	authPrefix string // "Bearer " or "token "
	listParam  string // per_page or limit
}

func New(kind, apiBase, webBase string) *Client {
	c := &Client{
		kind:       kind,
		apiBase:    strings.TrimRight(apiBase, "/"),
		webBase:    strings.TrimRight(webBase, "/"),
		authPrefix: "Bearer ",
		listParam:  "per_page",
	}
	if kind == "gitea" {
		c.authPrefix = "token "
		c.listParam = "limit"
	}
	return c
}

func (c *Client) CloneURL(owner, repo string) string {
	return fmt.Sprintf("%s/%s/%s.git", c.webBase, url.PathEscape(owner), url.PathEscape(repo))
}

const (
	openPRPageSize = 100
	maxOpenPRPages = 50
)

// Gitea can return 404 for the pulls endpoint until the first commit.
// Confirm the repository is empty instead of hiding access or routing errors.
func (c *Client) emptyRepo(ctx context.Context, pat, owner, repo string) bool {
	endpoint := fmt.Sprintf("%s/repos/%s/%s", c.apiBase, url.PathEscape(owner), url.PathEscape(repo))
	body, err := c.do(ctx, pat, http.MethodGet, endpoint, nil)
	var info struct {
		Empty bool `json:"empty"`
	}
	return err == nil && json.Unmarshal(body, &info) == nil && info.Empty
}

func (c *Client) ListOpenPullRequests(ctx context.Context, pat, owner, repo string) ([]PullRequest, error) {
	var all []PullRequest
	seen := make(map[int]bool)
	for page := 1; ; page++ {
		batch, err := c.listOpenPage(ctx, pat, owner, repo, page)
		if err != nil {
			if status, ok := err.(*httpError); ok && status.code == http.StatusNotFound && c.kind == "gitea" && page == 1 && c.emptyRepo(ctx, pat, owner, repo) {
				return nil, nil
			}
			return nil, err
		}
		before := len(all)
		for _, pr := range batch {
			if !seen[pr.Number] {
				all = append(all, pr)
				seen[pr.Number] = true
			}
		}
		if len(batch) == 0 || len(all) == before {
			return all, nil
		}
		if page >= maxOpenPRPages {
			return nil, fmt.Errorf("open pull requests exceed %d pages (%d per page)", maxOpenPRPages, openPRPageSize)
		}
	}
}

func (c *Client) listOpenPage(ctx context.Context, pat, owner, repo string, page int) ([]PullRequest, error) {
	url := fmt.Sprintf("%s/repos/%s/%s/pulls?state=open&%s=%d&page=%d", c.apiBase, owner, repo, c.listParam, openPRPageSize, page)
	body, err := c.do(ctx, pat, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	var raw []struct {
		Draft     bool      `json:"draft"`
		UpdatedAt time.Time `json:"updated_at"`
		Number    int       `json:"number"`
		Title     string    `json:"title"`
		Body      string    `json:"body"`
		Base      struct {
			Ref string `json:"ref"`
		} `json:"base"`
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
		Labels []struct {
			Name string `json:"name"`
		} `json:"labels"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	out := make([]PullRequest, 0, len(raw))
	for _, pr := range raw {
		labels := make([]string, 0, len(pr.Labels))
		for _, l := range pr.Labels {
			labels = append(labels, l.Name)
		}
		out = append(out, PullRequest{
			Number:    pr.Number,
			Draft:     pr.Draft,
			UpdatedAt: pr.UpdatedAt,
			Title:     pr.Title,
			Body:      pr.Body,
			BaseRef:   pr.Base.Ref,
			HeadSHA:   pr.Head.SHA,
			Labels:    labels,
		})
	}
	return out, nil
}

func (c *Client) GetPullRequest(ctx context.Context, pat, owner, repo string, prNumber int) (PullRequest, error) {
	url := fmt.Sprintf("%s/repos/%s/%s/pulls/%d", c.apiBase, owner, repo, prNumber)
	body, err := c.do(ctx, pat, http.MethodGet, url, nil)
	if err != nil {
		return PullRequest{}, err
	}
	var raw struct {
		Merged bool   `json:"merged"`
		State  string `json:"state"`
		Number int    `json:"number"`
		Title  string `json:"title"`
		Body   string `json:"body"`
		Base   struct {
			Ref string `json:"ref"`
		} `json:"base"`
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
		Labels []struct {
			Name string `json:"name"`
		} `json:"labels"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return PullRequest{}, err
	}
	switch {
	case raw.Merged || raw.State == "merged":
		return PullRequest{}, fmt.Errorf("%w: #%d", ErrPullMerged, prNumber)
	case raw.State == "closed":
		return PullRequest{}, fmt.Errorf("%w: #%d", ErrPullClosed, prNumber)
	case raw.State != "open" || strings.TrimSpace(raw.Head.SHA) == "":
		return PullRequest{}, fmt.Errorf("invalid pull request state or missing head: #%d", prNumber)
	}
	labels := make([]string, 0, len(raw.Labels))
	for _, l := range raw.Labels {
		labels = append(labels, l.Name)
	}
	return PullRequest{
		Number:  raw.Number,
		Title:   raw.Title,
		Body:    raw.Body,
		BaseRef: raw.Base.Ref,
		HeadSHA: raw.Head.SHA,
		Labels:  labels,
	}, nil
}

func (c *Client) RemoveLabel(ctx context.Context, pat, owner, repo string, prNumber int, label string) error {
	id := label
	if c.kind == "gitea" {
		n, err := c.giteaIssueLabelID(ctx, pat, owner, repo, prNumber, label)
		if err != nil {
			return err
		}
		id = fmt.Sprintf("%d", n)
	}
	u := fmt.Sprintf("%s/repos/%s/%s/issues/%d/labels/%s", c.apiBase, owner, repo, prNumber, id)
	_, err := c.do(ctx, pat, http.MethodDelete, u, nil)
	return err
}

func (c *Client) giteaIssueLabelID(ctx context.Context, pat, owner, repo string, prNumber int, name string) (int64, error) {
	body, err := c.do(ctx, pat, http.MethodGet,
		fmt.Sprintf("%s/repos/%s/%s/issues/%d/labels", c.apiBase, owner, repo, prNumber), nil)
	if err != nil {
		return 0, err
	}
	var labels []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(body, &labels); err != nil {
		return 0, err
	}
	for _, l := range labels {
		if l.Name == name && l.ID != 0 {
			return l.ID, nil
		}
	}
	return 0, fmt.Errorf("label %q not found on issue", name)
}

func (c *Client) CreatePullRequestReview(ctx context.Context, pat, owner, repo string, prNumber int, headSHA, body, event string, comments []ReviewComment) (string, error) {
	type payloadComment struct {
		Path      string `json:"path"`
		Line      int    `json:"line,omitempty"`
		StartLine int    `json:"start_line,omitempty"`
		Body      string `json:"body"`
	}
	commentsPayload := make([]payloadComment, 0, len(comments))
	for _, cm := range comments {
		if cm.Path == "" {
			continue
		}
		line := cm.Line
		if line <= 0 {
			line = cm.StartLine
		}
		commentsPayload = append(commentsPayload, payloadComment{
			Path: cm.Path, Line: line, StartLine: cm.StartLine, Body: cm.Body,
		})
	}
	if event == "" {
		event = "COMMENT"
	}
	payload := map[string]any{
		"commit_id": headSHA,
		"body":      body,
		"event":     event,
		"comments":  commentsPayload,
	}
	respBody, err := c.do(ctx, pat, http.MethodPost,
		fmt.Sprintf("%s/repos/%s/%s/pulls/%d/reviews", c.apiBase, owner, repo, prNumber), payload)
	if err != nil {
		return "", err
	}
	var out struct {
		HTMLURL string `json:"html_url"`
	}
	_ = json.Unmarshal(respBody, &out)
	return out.HTMLURL, nil
}

func (c *Client) CreateIssueComment(ctx context.Context, pat, owner, repo string, prNumber int, body string) (string, error) {
	respBody, err := c.do(ctx, pat, http.MethodPost,
		fmt.Sprintf("%s/repos/%s/%s/issues/%d/comments", c.apiBase, owner, repo, prNumber),
		map[string]string{"body": body})
	if err != nil {
		return "", err
	}
	var out struct {
		HTMLURL string `json:"html_url"`
	}
	_ = json.Unmarshal(respBody, &out)
	return out.HTMLURL, nil
}

type httpError struct {
	code int
	error
}

func (c *Client) do(ctx context.Context, pat, method, url string, payload any) ([]byte, error) {
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if pat != "" {
		req.Header.Set("Authorization", c.authPrefix+pat)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return nil, &httpError{resp.StatusCode, fmt.Errorf("git host API HTTP %d %s %s: %s", resp.StatusCode, method, url, strings.TrimSpace(string(respBody)))}
	}
	return respBody, nil
}

// CommitAuthorEmail resolves the exact reviewed revision, even after a new push.
func (c *Client) CommitAuthorEmail(ctx context.Context, pat, owner, repo, sha string) (string, error) {
	author, err := c.CommitAuthor(ctx, pat, owner, repo, sha)
	return author.Email, err
}

type Author struct{ Email, Login string }

func (c *Client) CommitAuthor(ctx context.Context, pat, owner, repo, sha string) (Author, error) {
	if len(sha) != 40 && len(sha) != 64 {
		return Author{}, fmt.Errorf("missing full commit SHA")
	}
	if _, err := hex.DecodeString(sha); err != nil {
		return Author{}, fmt.Errorf("invalid commit SHA")
	}
	path := "commits/"
	if c.kind == "gitea" {
		path = "git/commits/"
	}
	endpoint := fmt.Sprintf("%s/repos/%s/%s/%s%s?stat=false&files=false", c.apiBase, url.PathEscape(owner), url.PathEscape(repo), path, sha)
	body, err := c.do(ctx, pat, http.MethodGet, endpoint, nil)
	if err != nil {
		return Author{}, fmt.Errorf("commit lookup failed")
	}
	var commit struct {
		SHA    string
		Author struct{ Login string }
		Commit struct{ Author struct{ Email string } }
	}
	if json.Unmarshal(body, &commit) != nil || !strings.EqualFold(commit.SHA, sha) {
		return Author{}, fmt.Errorf("commit identity mismatch")
	}
	email := strings.ToLower(strings.TrimSpace(commit.Commit.Author.Email))
	if addr, err := mail.ParseAddress(email); err != nil || addr.Address != email {
		return Author{}, fmt.Errorf("invalid author email")
	}
	return Author{Email: email, Login: commit.Author.Login}, nil
}
