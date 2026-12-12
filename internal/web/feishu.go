package web

import (
	"fmt"
	"net/http"
	"strings"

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
