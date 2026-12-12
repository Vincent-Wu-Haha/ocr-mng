package web

import (
	"github.com/jo3qma/ocr-mng/internal/feishu"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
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
	if !strings.Contains(send(page, nil, true, 200), "请先保存应用") {
		t.Fatal("missing setup")
	}
	form := url.Values{"repo": {rid}, "success": {"on"}, "thread": {"on"}, "message": {"Review {repo}"}, "reply": {"Please check"}}
	send("/feishu/route", form, true, 303)
	form.Set("enabled", "on")
	send("/feishu/route", form, true, 400)
	app := feishu.App{ID: "cli_test", Secret: "secret-not-for-page"}
	if err := s.store.SaveFeishuApp(ctx, app); err != nil {
		t.Fatal(err)
	}
	if got, err := s.store.FeishuApp(ctx); err != nil || got != app {
		t.Fatal("credentials not persisted")
	}
	send("/feishu/route", form, true, 409)
	form.Set("app_id", app.ID)
	form.Set("chat", "oc_one")
	form.Set("member", "ou_two")
	send("/feishu/route", form, true, 303)
	saved, err := s.store.Feishu(ctx, id)
	if err != nil || saved.Route == nil || !saved.Route.Enabled || !saved.Route.Thread || saved.Route.OnFailure || saved.Route.MemberID != "ou_two" {
		t.Fatal("wrong settings")
	}
	body := send(page, nil, true, 200)
	if strings.Contains(body, app.Secret) || !strings.Contains(body, "oc_one") || !strings.Contains(body, "ou_two") || !strings.Contains(body, "</html>") {
		t.Fatal("rendered config")
	}
	send("/repos/"+rid+"/feishu", url.Values{"disconnect": {"on"}}, true, 409)
	form.Set("member", "all")
	send("/feishu/route", form, true, 400)
	if err := s.store.SaveFeishuApp(ctx, feishu.App{ID: "cli_new", Secret: "new"}); err != nil {
		t.Fatal(err)
	}
	body = send(page, nil, true, 200)
	if !strings.Contains(body, "应用已变更") || strings.Contains(body, "ou_two") {
		t.Fatal("route should be suspended")
	}
}
