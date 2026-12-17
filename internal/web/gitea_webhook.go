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
	notice, ok := event.notice(kind, raw, s.GiteaWebhook.IgnoreUsers)
	if ok {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		if err := s.forwardNotice(ctx, event.Repository.FullName, notice); err != nil {
			slog.Error("Gitea human review notification failed", "host_id", s.GiteaWebhook.HostID, "pr", notice.number, "err", err)
			http.Error(w, "notification failed", http.StatusBadGateway)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) forwardNotice(ctx context.Context, fullName string, notice reviewNotice) error {
	id, err := s.store.WebhookRepoID(ctx, s.GiteaWebhook.HostID, fullName)
	if err != nil || id == 0 {
		return err
	}
	repo, err := s.store.GetRepo(ctx, id)
	if err != nil || repo.HostKind != "gitea" || repo.GitHostID != s.GiteaWebhook.HostID || !repo.Enabled || !strings.EqualFold(repo.Owner+"/"+repo.Name, fullName) {
		return err
	}
	hook, err := s.store.Feishu(ctx, id)
	if err != nil || hook.Route == nil || !hook.Route.Enabled {
		return err
	}
	if notice.requestReview {
		if hook.Route.ReviewerID == "" && hook.Route.SecondReviewerID == "" {
			return nil
		}
	} else if !hook.Route.ByAuthor {
		return nil
	}
	return s.deliverOnce(ctx, id, notice.key, func() error {
		return s.deliverNotice(ctx, repo, *hook.Route, notice)
	})
}

func (s *Server) deliverOnce(ctx context.Context, id int64, key string, send func() error) error {
	claimed, err := s.store.ClaimWebhook(ctx, id, key)
	if err != nil || !claimed {
		return err
	}
	sendErr := send()
	// Persist the outcome even if the sender timed out waiting for Feishu.
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	err = s.store.FinishWebhook(finish, id, key, sendErr == nil)
	return errors.Join(sendErr, err)
}

func (s *Server) deliverNotice(ctx context.Context, repo store.RepoView, route feishu.Route, notice reviewNotice) error {
	host, err := s.store.GetGitHost(ctx, repo.GitHostID)
	if err != nil {
		return err
	}
	pat, err := s.store.RepoPAT(ctx, repo.ID)
	if err != nil {
		return err
	}
	client := githost.New(host.Kind, host.APIBaseURL, host.WebBaseURL)
	var title string
	// New requests must still refer to the current open revision. For comments,
	// resolve the current PR only when an older payload omitted the head SHA.
	if notice.requestReview || notice.sha == "" {
		pr, err := client.GetPullRequest(ctx, pat, repo.Owner, repo.Name, notice.number)
		if notice.requestReview && (errors.Is(err, githost.ErrPullMerged) || errors.Is(err, githost.ErrPullClosed)) {
			return nil
		}
		if err != nil || pr.Number != notice.number {
			return errors.New("cannot verify PR head")
		}
		if notice.requestReview && !strings.EqualFold(pr.HeadSHA, notice.sha) {
			return nil
		}
		title = pr.Title
		notice.sha = pr.HeadSHA
	}
	author, err := client.CommitAuthor(ctx, pat, repo.Owner, repo.Name, notice.sha)
	if err != nil || (!notice.requestReview && strings.EqualFold(author.Login, notice.reviewer)) {
		return err
	}
	app, err := s.store.FeishuApp(ctx)
	if err != nil {
		return err
	}
	key := fmt.Sprintf("human:%d:%s", repo.ID, notice.key)
	if notice.requestReview {
		message := notice.requestMessage(host, repo, title, author.Login)
		var failures []error
		for _, id := range []string{route.ReviewerID, route.SecondReviewerID} {
			if id == "" {
				continue
			}
			// A partial failure releases the event for redelivery. Keep a receipt
			// per recipient so the successful DM will not be repeated.
			receipt := fmt.Sprintf("%s:%x", notice.key, sha256.Sum256([]byte(id)))
			err := s.deliverOnce(ctx, repo.ID, receipt, func() error {
				sent, err := app.RequestReview(ctx, route, id, author.Email, message, key)
				if sent {
					slog.Info("sent private review request", "repo_id", repo.ID, "pr", notice.number, "head", notice.sha)
				}
				return err
			})
			if err != nil {
				failures = append(failures, err)
			}
		}
		return errors.Join(failures...)
	}
	if err := app.SendReviewToAuthor(ctx, route, author.Email, notice.message(host, repo), key); err != nil {
		return err
	}
	slog.Info("sent human review notification", "repo_id", repo.ID, "pr", notice.number)
	return nil
}
