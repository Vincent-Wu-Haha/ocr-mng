package web

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jo3qma/ocr-mng/internal/feishu"
	"github.com/jo3qma/ocr-mng/internal/githost"
	"github.com/jo3qma/ocr-mng/internal/store"
)

func (s *Server) giteaWebhook(w http.ResponseWriter, r *http.Request) {
	sig, err := hex.DecodeString(r.Header.Get("X-Gitea-Signature"))
	if err != nil || len(sig) != sha256.Size {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if err != nil {
		http.Error(w, "invalid request body", http.StatusRequestEntityTooLarge)
		return
	}
	mac := hmac.New(sha256.New, []byte(s.GiteaWebhook.Secret))
	mac.Write(raw)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}
	var event giteaEvent
	if json.Unmarshal(raw, &event) != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	kind := r.Header.Get("X-Gitea-Event-Type")
	if kind == "" {
		kind = r.Header.Get("X-Gitea-Event")
	}
	slog.Info("verified Gitea webhook", "host_id", s.GiteaWebhook.HostID, "event", kind, "repo", event.Repository.FullName)
	comment, ok := event.comment(kind, raw, s.GiteaWebhook.IgnoreUsers)
	if ok {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		if err := s.forwardComment(ctx, event.Repository.FullName, comment); err != nil {
			slog.Error("Gitea human review notification failed", "host_id", s.GiteaWebhook.HostID, "pr", comment.number, "err", err)
			http.Error(w, "notification failed", http.StatusBadGateway)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) forwardComment(ctx context.Context, fullName string, comment humanComment) error {
	id, err := s.store.WebhookRepoID(ctx, s.GiteaWebhook.HostID, fullName)
	if err != nil || id == 0 {
		return err
	}
	repo, err := s.store.GetRepo(ctx, id)
	if err != nil || repo.HostKind != "gitea" || repo.GitHostID != s.GiteaWebhook.HostID || !repo.Enabled || !strings.EqualFold(repo.Owner+"/"+repo.Name, fullName) {
		return err
	}
	hook, err := s.store.Feishu(ctx, id)
	if err != nil || hook.Route == nil || !hook.Route.Enabled || !hook.Route.ByAuthor {
		return err
	}
	claimed, err := s.store.ClaimWebhook(ctx, id, comment.key)
	if err != nil || !claimed {
		return err
	}
	sendErr := s.notifyAuthor(ctx, repo, *hook.Route, comment)
	// Persist the outcome even if the sender timed out waiting for Feishu.
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	err = s.store.FinishWebhook(finish, id, comment.key, sendErr == nil)
	return errors.Join(sendErr, err)
}

func (s *Server) notifyAuthor(ctx context.Context, repo store.RepoView, route feishu.Route, comment humanComment) error {
	host, err := s.store.GetGitHost(ctx, repo.GitHostID)
	if err != nil {
		return err
	}
	pat, err := s.store.RepoPAT(ctx, repo.ID)
	if err != nil {
		return err
	}
	client := githost.New(host.Kind, host.APIBaseURL, host.WebBaseURL)
	if comment.sha == "" {
		// Older issue_comment payloads only identify the PR by number.
		pr, err := client.GetPullRequest(ctx, pat, repo.Owner, repo.Name, comment.number)
		if err != nil || pr.Number != comment.number {
			return errors.New("cannot resolve PR head")
		}
		comment.sha = pr.HeadSHA
	}
	author, err := client.CommitAuthor(ctx, pat, repo.Owner, repo.Name, comment.sha)
	if err != nil || strings.EqualFold(author.Login, comment.reviewer) {
		return err
	}
	app, err := s.store.FeishuApp(ctx)
	if err != nil {
		return err
	}
	key := fmt.Sprintf("human:%d:%s", repo.ID, comment.key)
	if err := app.SendReviewToAuthor(ctx, route, author.Email, comment.message(host, repo), key); err != nil {
		return err
	}
	slog.Info("sent human review notification", "repo_id", repo.ID, "pr", comment.number)
	return nil
}
