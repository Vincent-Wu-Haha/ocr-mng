package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jo3qma/ocr-mng/internal/feishu"
	"github.com/jo3qma/ocr-mng/internal/store"
)

func (s *Server) saveFeishu(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	if _, err := s.store.GetRepo(r.Context(), id); err != nil {
		http.NotFound(w, r)
		return
	}
	existing, err := s.store.Feishu(r.Context(), id)
	if err != nil {
		http.Error(w, "无法读取通知配置", 500)
		return
	}
	if existing.Route != nil && r.FormValue("replace_route") != "on" {
		http.Error(w, "请确认用普通机器人替换当前话题配置", http.StatusConflict)
		return
	}
	cfg := store.FeishuHook{URL: strings.TrimSpace(r.FormValue("webhook")), Secret: strings.TrimSpace(r.FormValue("signing_secret"))}
	if r.FormValue("disconnect") == "on" {
		cfg = store.FeishuHook{}
	} else if !feishu.ValidURL(cfg.URL) {
		http.Error(w, "Expected a Feishu group bot webhook under https://open.feishu.cn/open-apis/bot/v2/hook/", 400)
		return
	}
	if err := s.store.SaveFeishu(r.Context(), id, cfg); err != nil {
		http.Error(w, "Could not save bot settings", 500)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/repos/%d/edit?flash=updated", id), http.StatusSeeOther)
}

func (s *Server) feishuPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "no-store")
	repos, err := s.store.ListRepos(ctx)
	if err != nil {
		http.Error(w, "无法读取仓库", 500)
		return
	}
	app, err := s.store.FeishuApp(ctx)
	if err != nil {
		http.Error(w, "无法读取应用设置", 500)
		return
	}
	p := s.pageLayout(r, "page.repos", NavFeishu)
	p.Title = "飞书通知"
	hooks, err := s.store.ListFeishu(ctx)
	if err != nil {
		http.Error(w, "无法读取仓库通知配置", 500)
		return
	}
	type routeRow struct {
		ID                      int64
		Name, Host              string
		Legacy, Mismatch, Saved bool
		Route                   feishu.Route
	}
	data := struct {
		page
		Rows   []routeRow
		RepoID int64
		AppID  string
	}{page: p, AppID: app.ID}
	selected, _ := strconv.ParseInt(r.URL.Query().Get("repo"), 10, 64)
	for _, repo := range repos {
		cfg := hooks[repo.ID]
		row := routeRow{ID: repo.ID, Name: repo.Owner + "/" + repo.Name, Host: repo.HostName, Legacy: cfg.URL != "", Saved: cfg.Route != nil,
			Route: feishu.Route{ByAuthor: true, Thread: true, OnSuccess: true, OnFailure: true, Message: feishu.DefaultMessage, Reply: feishu.DefaultReply}}
		if cfg.Route != nil {
			row.Route = *cfg.Route
			if row.Route.AppID != "" && row.Route.AppID != app.ID {
				row.Mismatch = true
				row.Route.Enabled = false
				row.Route.ChatID = ""
				row.Route.MemberID = ""
				row.Route.ArchitectureMemberID = ""
				row.Route.ReviewerID = ""
				row.Route.SecondReviewerID = ""
			}
		}
		if row.ID == selected {
			data.RepoID = row.ID
		}
		data.Rows = append(data.Rows, row)
	}
	if r.URL.Query().Has("repo") && data.RepoID == 0 && len(repos) > 0 {
		http.NotFound(w, r)
		return
	}
	switch r.URL.Query().Get("saved") {
	case "app":
		data.Flash = "已验证并保存应用凭据，未发送消息。"
	case "route":
		data.Flash = "已保存该仓库的通知配置。"
	}
	render(w, "feishu", data)
}

func (s *Server) feishuOptions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	app, err := s.store.FeishuApp(ctx)
	if err != nil {
		http.Error(w, "无法读取应用设置", 500)
		return
	}
	choices, err := app.List(ctx, r.URL.Query().Get("chat"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(choices)
}

func (s *Server) feishuApp(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	ctx := r.Context()
	app := feishu.App{ID: strings.TrimSpace(r.PostFormValue("app_id")), Secret: strings.TrimSpace(r.PostFormValue("secret"))}
	prev, err := s.store.FeishuApp(ctx)
	if err != nil {
		http.Error(w, "无法读取应用设置", 500)
		return
	}
	if prev.ID != "" && app.ID != prev.ID && r.PostFormValue("replace") != "on" {
		http.Error(w, "更换应用会暂停原应用的通知，请确认更换", http.StatusConflict)
		return
	}
	if app.ID == prev.ID {
		app.AuthorIDs = prev.AuthorIDs
	}
	if err := app.Verify(ctx); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	if err := s.store.SaveFeishuApp(ctx, app); err != nil {
		http.Error(w, "保存失败", 500)
		return
	}
	id, _ := strconv.ParseInt(r.PostFormValue("repo"), 10, 64)
	if id == 0 {
		http.Redirect(w, r, "/feishu?saved=app", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/feishu?repo=%d&saved=app", id), http.StatusSeeOther)
}

func (s *Server) feishuRoute(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 32768)
	ctx := r.Context()
	value := func(k string) string { return strings.TrimSpace(r.PostFormValue(k)) }
	on := func(k string) bool { return value(k) == "on" }
	id, err := strconv.ParseInt(value("repo"), 10, 64)
	if err != nil {
		http.Error(w, "请选择仓库", 400)
		return
	}
	if _, err := s.store.GetRepo(ctx, id); err != nil {
		http.NotFound(w, r)
		return
	}
	app, err := s.store.FeishuApp(ctx)
	if err != nil {
		http.Error(w, "无法读取应用设置", 500)
		return
	}
	if value("app_id") != app.ID {
		http.Error(w, "应用已变更，请刷新后重新配置", http.StatusConflict)
		return
	}
	cfg, err := s.store.Feishu(ctx, id)
	if err != nil {
		http.Error(w, "无法读取配置", 500)
		return
	}
	if cfg.URL != "" && !on("replace_hook") {
		http.Error(w, "请确认替换普通群机器人", http.StatusConflict)
		return
	}
	route := feishu.Route{
		AppID: app.ID, ChatID: value("chat"), MemberID: value("member"),
		ArchitectureMemberID: value("architecture_member"),
		ReviewerID:           value("reviewer"),
		SecondReviewerID:     value("second_reviewer"),
		ByAuthor:             on("by_author"), Enabled: on("enabled"), Thread: on("thread"),
		OnSuccess: on("success"), OnFailure: on("failure"), Message: value("message"), Reply: value("reply"),
	}
	// Older pages omit the new field. Do not drop a configured recipient when
	// saving unrelated options, or carry the ID across groups or applications.
	var previous, previousReviewer, previousSecond string
	if saved := cfg.Route; saved != nil && saved.AppID == app.ID {
		previous = saved.ArchitectureMemberID
		previousReviewer, previousSecond = saved.ReviewerID, saved.SecondReviewerID
		if saved.ChatID == route.ChatID {
			if !r.PostForm.Has("reviewer") {
				route.ReviewerID = previousReviewer
			}
			if !r.PostForm.Has("second_reviewer") {
				route.SecondReviewerID = previousSecond
			}
		}
		if !r.PostForm.Has("architecture_member") && saved.ChatID == route.ChatID {
			route.ArchitectureMemberID = previous
		}
	}
	if r.PostForm.Has("previous_architecture_member") && value("previous_architecture_member") != previous {
		http.Error(w, "架构负责人已变更，请刷新后重新配置", http.StatusConflict)
		return
	}
	if (r.PostForm.Has("previous_reviewer") && value("previous_reviewer") != previousReviewer) ||
		(r.PostForm.Has("previous_second_reviewer") && value("previous_second_reviewer") != previousSecond) {
		http.Error(w, "仓库负责人已变更，请刷新后重新配置", http.StatusConflict)
		return
	}
	if route.ByAuthor {
		route.MemberID = ""
	}
	if err := route.Validate(); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	if err := s.store.SaveFeishu(ctx, id, store.FeishuHook{Route: &route}); err != nil {
		http.Error(w, "保存失败", 500)
		return
	}
	if r.Header.Get("Accept") == "application/json" {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"repo": id, "enabled": route.Enabled})
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/feishu?repo=%d&saved=route#repo-%d", id, id), http.StatusSeeOther)
}
