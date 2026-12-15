package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/jo3qma/ocr-mng/internal/feishu"
	"github.com/jo3qma/ocr-mng/internal/store"
)

func TestFeishuRouting(t *testing.T) {
	s, id := testServerWithRepo(t)
	h := s.Handler()
	ctx := t.Context()
	send := func(path string, form url.Values, auth bool, status int) string {
		method := "GET"
		if form != nil {
			method = "POST"
		}
		req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		if auth {
			req.SetBasicAuth("admin", "admin")
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("unexpected %d for %s", rec.Code, path)
		}
		return rec.Body.String()
	}
	for _, path := range []string{"/feishu", "/feishu/options"} {
		send(path, nil, false, http.StatusUnauthorized)
	}
	for _, path := range []string{"/feishu/app", "/feishu/route"} {
		send(path, url.Values{}, false, http.StatusUnauthorized)
	}
	rid := strconv.FormatInt(id, 10)
	page := "/feishu?repo=" + rid
	for _, path := range []string{"/repos", "/repos/" + rid + "/edit"} {
		body := send(path, nil, true, 200)
		if !strings.Contains(body, `href="/feishu?repo=`+rid+`#repo-`+rid+`"`) || !strings.Contains(body, `href="/static/app.css"`) {
			t.Fatalf("missing notification link or stylesheet on %s", path)
		}
	}
	if body := send(page, nil, true, 200); strings.Count(body, `href="/feishu" aria-current="page"`)+strings.Count(body, `href="/feishu" data-type="standard" data-size="regular" data-current aria-current="page"`) != 2 {
		t.Fatal("missing active notification navigation")
	}
	if !strings.Contains(send(page, nil, true, 200), "请先保存应用") {
		t.Fatal("missing setup")
	}
	form := url.Values{"repo": {rid}, "success": {"on"}, "thread": {"on"}, "message": {"Review {repo}"}, "reply": {"Please check"}}
	send("/feishu/route", form, true, 303)
	form.Set("enabled", "on")
	send("/feishu/route", form, true, 400)
	app := feishu.App{ID: "cli_test", Secret: "secret-not-for-page", AuthorIDs: map[string]string{"private@example.org": "ou_author"}}
	if err := s.store.SaveFeishuApp(ctx, app); err != nil {
		t.Fatal(err)
	}
	if got, err := s.store.FeishuApp(ctx); err != nil || !reflect.DeepEqual(got, app) {
		t.Fatal("credentials not persisted")
	}
	send("/feishu/route", form, true, 409)
	form.Set("app_id", app.ID)
	form.Set("chat", "oc_one")
	form.Set("member", "ou_two")
	form.Set("architecture_member", "ou_arch")
	send("/feishu/route", form, true, 303)
	saved, err := s.store.Feishu(ctx, id)
	if err != nil || saved.Route == nil || !saved.Route.Enabled || !saved.Route.Thread || saved.Route.OnFailure || saved.Route.MemberID != "ou_two" || saved.Route.ArchitectureMemberID != "ou_arch" {
		t.Fatal("wrong settings")
	}
	body := send(page, nil, true, 200)
	if strings.Contains(body, app.Secret) || strings.Contains(body, "private@example.org") || !strings.Contains(body, "oc_one") || !strings.Contains(body, "ou_two") || !strings.Contains(body, "</html>") {
		t.Fatal("rendered config")
	}
	if !strings.Contains(body, "服务端架构问题 @") || !strings.Contains(body, `name="architecture_member" value="ou_arch"`) ||
		!strings.Contains(body, "只 @ 架构负责人") || !strings.Contains(body, "有 1 条服务端架构问题，请核实。") {
		t.Fatal("architecture recipient missing from settings")
	}
	send("/repos/"+rid+"/feishu", url.Values{"disconnect": {"on"}}, true, 409)
	// An old page without this field must not drop an existing recipient.
	form.Del("architecture_member")
	form.Set("by_author", "on")
	send("/feishu/route", form, true, 303)
	author, err := s.store.Feishu(ctx, id)
	if err != nil || author.Route == nil || !author.Route.ByAuthor || author.Route.MemberID != "" || author.Route.ArchitectureMemberID != "ou_arch" {
		t.Fatal("switching to author mode changed the wrong recipient")
	}
	form.Set("previous_architecture_member", "")
	form.Set("architecture_member", "")
	send("/feishu/route", form, true, 409)
	form.Set("previous_architecture_member", "ou_arch")
	form.Set("architecture_member", "all")
	send("/feishu/route", form, true, 400)
	form.Set("architecture_member", "")
	send("/feishu/route", form, true, 303)
	if cfg, err := s.store.Feishu(ctx, id); err != nil || cfg.Route == nil || !cfg.Route.ByAuthor || cfg.Route.ArchitectureMemberID != "" {
		t.Fatal("explicitly clearing architecture recipient failed")
	}
	form.Set("previous_architecture_member", "")
	form.Set("architecture_member", "ou_arch")
	send("/feishu/route", form, true, 303)
	form.Del("previous_architecture_member")
	form.Del("architecture_member")
	form.Set("chat", "oc_next")
	send("/feishu/route", form, true, 303)
	if cfg, err := s.store.Feishu(ctx, id); err != nil || cfg.Route == nil || cfg.Route.ArchitectureMemberID != "" {
		t.Fatal("carried architecture recipient to another group")
	}
	form.Set("architecture_member", "ou_arch")
	send("/feishu/route", form, true, 303)
	form.Del("by_author")
	form.Set("member", "all")
	send("/feishu/route", form, true, 400)
	if err := s.store.SaveFeishuApp(ctx, feishu.App{ID: "cli_new", Secret: "new"}); err != nil {
		t.Fatal(err)
	}
	body = send(page, nil, true, 200)
	if !strings.Contains(body, "应用已变更") || strings.Contains(body, "ou_two") || strings.Contains(body, "ou_arch") {
		t.Fatal("route should be suspended")
	}
}

func TestIndependentFeishuRows(t *testing.T) {
	s, first := testServerWithRepo(t)
	ctx := t.Context()
	base, err := s.store.GetRepo(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.store.CreateRepo(ctx, store.Repo{GitHostID: base.GitHostID, Owner: "acme", Name: "backend", DefaultBranch: "main", CommentMode: "comment", TriggerLabel: "@auto"}, "")
	if err != nil {
		t.Fatal(err)
	}
	app := feishu.App{ID: "cli_example", Secret: "not-for-html"}
	if err := s.store.SaveFeishuApp(ctx, app); err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	save := func(id int64, suffix string, enabled bool) {
		t.Helper()
		form := url.Values{"app_id": {app.ID}, "repo": {strconv.FormatInt(id, 10)}, "chat": {"oc_" + suffix}, "member": {"ou_" + suffix}, "thread": {"on"}, "message": {"Notice " + suffix}, "reply": {"Reply " + suffix}, "failure": {"on"}}
		form.Set("architecture_member", "ou_arch_"+suffix)
		if enabled {
			form.Set("enabled", "on")
		}
		req := httptest.NewRequest(http.MethodPost, "/feishu/route", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")
		req.SetBasicAuth("admin", "admin")
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		var ack struct {
			Repo    int64
			Enabled bool
		}
		if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &ack) != nil || ack.Repo != id || ack.Enabled != enabled {
			t.Fatalf("save response: %s", res.Body)
		}
	}
	save(first, "alpha", true)
	save(second, "beta", true)
	save(first, "gamma", false)
	req := httptest.NewRequest(http.MethodGet, "/feishu?repo="+strconv.FormatInt(second, 10), nil)
	req.SetBasicAuth("admin", "admin")
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	html := res.Body.String()
	if strings.Contains(html, app.Secret) || strings.Contains(html, "oc_alpha") || strings.Count(html, `action="/feishu/route"`) != 2 {
		t.Fatal("wrong row count or stale data")
	}
	for id, suffix := range map[int64]string{first: "gamma", second: "beta"} {
		_, rest, ok := strings.Cut(html, `id="repo-`+strconv.FormatInt(id, 10)+`"`)
		row, _, _ := strings.Cut(rest, "</form>")
		if !ok || !strings.Contains(row, "oc_"+suffix) || !strings.Contains(row, "ou_"+suffix) || !strings.Contains(row, "ou_arch_"+suffix) || !strings.Contains(row, "Notice "+suffix) || strings.Contains(row, "已启用") != (id == second) {
			t.Fatal("row mismatch", id)
		}
	}
}
