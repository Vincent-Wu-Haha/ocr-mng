package review

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jo3qma/ocr-mng/internal/config"
	"github.com/jo3qma/ocr-mng/internal/githost"
	"github.com/jo3qma/ocr-mng/internal/gitwork"
	"github.com/jo3qma/ocr-mng/internal/ocr"
	"github.com/jo3qma/ocr-mng/internal/store"
)

type Engine struct {
	cfg        config.Config
	store      *store.Store
	log        *slog.Logger
	running    atomic.Int32
	dispatchMu sync.Mutex // single-process only; SQL claim when splitting workers
	repoLocks  sync.Map   // repoID -> *sync.Mutex
}

var ErrManualReviewOnly = errors.New("AI reviews paused by RM_MANUAL_REVIEW_ONLY")

type ScheduleRequest struct {
	RepoID      int64
	PRNumber    int
	HeadSHA     string
	BaseRef     string
	TriggerKind string
}

func NewEngine(cfg config.Config, st *store.Store, log *slog.Logger) *Engine {
	if log == nil {
		log = slog.Default()
	}
	return &Engine{
		cfg:   cfg,
		store: st,
		log:   log,
	}
}

func (e *Engine) acquireGlobal(ctx context.Context) bool {
	if err := ctx.Err(); err != nil {
		return false
	}
	gs, err := e.store.GetGlobalSettings(ctx)
	max := 2
	if err == nil && gs.MaxConcurrentReviews > 0 {
		max = gs.MaxConcurrentReviews
	}
	for {
		if err := ctx.Err(); err != nil {
			return false
		}
		cur := e.running.Load()
		if int(cur) >= max {
			return false
		}
		if e.running.CompareAndSwap(cur, cur+1) {
			return true
		}
	}
}

func (e *Engine) releaseGlobal() {
	e.running.Add(-1)
}

// RunningReviews returns in-flight review goroutines (tests).
func (e *Engine) RunningReviews() int32 {
	return e.running.Load()
}

// ScheduleReview persists a pending Review Run, or no-ops when one is already active.
// Note: no max pending depth; monitor SQLite size in ops if the queue backs up.
func (e *Engine) ScheduleReview(ctx context.Context, req ScheduleRequest) error {
	if e.cfg.ManualReviewOnly {
		return ErrManualReviewOnly
	}
	if req.BaseRef == "" {
		repo, err := e.store.GetRepo(ctx, req.RepoID)
		if err != nil {
			return err
		}
		req.BaseRef = repo.DefaultBranch
	}
	if req.HeadSHA == "" && req.TriggerKind == "manual" {
		_, _, _, pr, baseRef, err := e.fetchPR(ctx, req.RepoID, req.PRNumber)
		if err != nil {
			return err
		}
		req.HeadSHA = pr.HeadSHA
		req.BaseRef = baseRef
	}
	_, created, err := e.store.CreatePendingReviewRunIfAbsent(ctx, store.ReviewRun{
		RepoID:      req.RepoID,
		PRNumber:    req.PRNumber,
		HeadSHA:     req.HeadSHA,
		BaseRef:     req.BaseRef,
		Status:      "pending",
		TriggerKind: req.TriggerKind,
	})
	if err != nil {
		return err
	}
	if created {
		e.tryDispatch(ctx)
	}
	return nil
}

func (e *Engine) Run(ctx context.Context) {
	if e.cfg.ManualReviewOnly {
		e.log.Info("manual review only: repository polling and AI review dispatch paused")
	}
	const interrupted = "interrupted: process restarted while review was in progress"
	if n, err := e.store.FailInterruptedReviewRuns(ctx, interrupted); err != nil {
		e.log.Error("recover interrupted reviews", "err", err)
	} else if n > 0 {
		e.log.Info("marked interrupted reviews as failed", "count", n)
	}
	// Prune before dispatch so in-flight run-* homes are not deleted under running reviews.
	gitwork.PruneMirrors(ctx, filepath.Join(e.cfg.DataDir, "mirrors"))
	PruneOrphanOCRHomes(filepath.Join(e.cfg.DataDir, "ocr-home"), e.log)
	e.tryDispatch(ctx)
	e.pollAll(ctx)

	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	retention := time.NewTicker(24 * time.Hour)
	defer retention.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.tryDispatch(ctx)
			e.pollAll(ctx)
		case <-retention.C:
			gs, err := e.store.GetGlobalSettings(ctx)
			if err == nil {
				if n, err := e.store.PurgeOldReviewRuns(ctx, gs.ReviewRunRetentionDays); err == nil && n > 0 {
					e.log.Info("purged old review runs", "count", n)
				}
			}
		}
	}
}

const dispatchTimeout = 30 * time.Second

// Dispatch fills available slots after a settings change or a batch submission.
func (e *Engine) Dispatch(ctx context.Context) { e.tryDispatch(ctx) }

func (e *Engine) Backfill(ctx context.Context, items []store.Revision) error {
	if e.cfg.ManualReviewOnly {
		return ErrManualReviewOnly
	}
	for _, item := range items {
		repo, _, _, pr, base, err := e.fetchPR(ctx, item.RepoID, item.Number)
		if err != nil {
			return fmt.Errorf("verify PR #%d: %w", item.Number, err)
		}
		if !repo.Enabled || repo.TriggerLabel != store.AutoTrigger || pr.Number != item.Number || pr.HeadSHA != item.Head || base != item.Base {
			return store.ErrPullChanged
		}
	}
	if err := e.store.QueueBackfills(ctx, items); err != nil {
		return err
	}
	e.tryDispatch(ctx)
	return nil
}

func (e *Engine) tryDispatch(parent context.Context) {
	if e.cfg.ManualReviewOnly {
		return
	}
	e.dispatchMu.Lock()
	defer e.dispatchMu.Unlock()

	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, dispatchTimeout)
	defer cancel()

	for {
		if err := ctx.Err(); err != nil {
			return
		}
		if !e.acquireGlobal(ctx) {
			return
		}
		run, ok, err := e.store.ClaimNextPendingReviewRun(ctx)
		if err != nil {
			e.releaseGlobal()
			e.log.Error("claim pending review", "err", err)
			return
		}
		if !ok {
			e.releaseGlobal()
			return
		}
		go e.runReview(run)
	}
}

func (e *Engine) pollAll(ctx context.Context) {
	if e.cfg.ManualReviewOnly {
		return
	}
	repos, err := e.store.ListRepos(ctx)
	if err != nil {
		e.log.Error("list repos", "err", err)
		return
	}
	gs, err := e.store.GetGlobalSettings(ctx)
	if err != nil {
		e.log.Error("global settings", "err", err)
		return
	}
	now := time.Now()
	for _, repo := range repos {
		if !repo.Enabled {
			continue
		}
		interval := gs.PollIntervalSeconds
		if repo.PollIntervalSeconds != nil {
			interval = *repo.PollIntervalSeconds
		}
		if interval < gs.MinPollIntervalSeconds {
			interval = gs.MinPollIntervalSeconds
		}
		if repo.LastPolledAt != nil && now.Sub(*repo.LastPolledAt) < time.Duration(interval)*time.Second {
			continue
		}
		if repo.TriggerLabel == store.AutoTrigger {
			ready, err := e.store.HasToken(ctx, repo.ID)
			if err != nil {
				e.log.Warn("check credentials", "repo_id", repo.ID, "error", err)
				_ = e.store.MarkRepoPolled(ctx, repo.ID, now)
				continue
			}
			if !ready {
				_ = e.store.MarkRepoPolled(ctx, repo.ID, now)
				continue
			}
		}
		if err := e.pollRepo(ctx, repo); err != nil {
			e.log.Error("poll repo", "repo", repo.Owner+"/"+repo.Name, "err", err)
		}
		_ = e.store.MarkRepoPolled(ctx, repo.ID, now)
	}
}

func (e *Engine) pollRepo(ctx context.Context, repo store.RepoView) error {
	host, err := e.store.GetGitHost(ctx, repo.GitHostID)
	if err != nil {
		return err
	}
	pat, err := e.store.RepoPAT(ctx, repo.ID)
	if err != nil {
		return err
	}
	client := githost.New(host.Kind, host.APIBaseURL, host.WebBaseURL)
	prs, err := client.ListOpenPullRequests(ctx, pat, repo.Owner, repo.Name)
	if err != nil {
		return err
	}
	inventory := make([]store.OpenPull, 0, len(prs))
	for _, pr := range prs {
		base := pr.BaseRef
		if base == "" {
			base = repo.DefaultBranch
		}
		inventory = append(inventory, store.OpenPull{
			Revision: store.Revision{RepoID: repo.ID, Number: pr.Number, Head: pr.HeadSHA, Base: base},
			Title:    pr.Title, Draft: pr.Draft, UpdatedAt: pr.UpdatedAt,
		})
	}
	queued, err := e.store.SyncOpenPulls(ctx, repo.Repo, inventory)
	if err != nil {
		return err
	}
	if queued > 0 {
		e.tryDispatch(ctx)
	}
	for i, pr := range prs {
		if repo.TriggerLabel == store.AutoTrigger {
			base := inventory[i].Base
			created, err := e.store.QueueRevision(ctx, repo.ID, pr.Number, pr.HeadSHA, base)
			if err != nil {
				return err
			}
			if created {
				e.tryDispatch(ctx)
			}
			continue
		}
		hasLabel := slices.Contains(pr.Labels, repo.TriggerLabel)
		snap, err := e.store.GetPRSnapshot(ctx, repo.ID, pr.Number)
		if err != nil {
			return err
		}
		deferSnap := snap
		deferSnap.HasTriggerLabel = hasLabel
		if !hasLabel {
			_ = e.store.SavePRSnapshot(ctx, deferSnap)
			continue
		}
		if snap.HasTriggerLabel {
			_ = e.store.SavePRSnapshot(ctx, deferSnap)
			continue
		}
		baseRef := pr.BaseRef
		if baseRef == "" {
			baseRef = repo.DefaultBranch
		}
		if err := e.ScheduleReview(ctx, ScheduleRequest{
			RepoID:      repo.ID,
			PRNumber:    pr.Number,
			HeadSHA:     pr.HeadSHA,
			BaseRef:     baseRef,
			TriggerKind: "label",
		}); err != nil {
			e.log.Error("schedule review", "repo_id", repo.ID, "pr_number", pr.Number, "err", err)
			continue
		}
		_ = e.store.SavePRSnapshot(ctx, deferSnap)
	}
	return nil
}

type sizeLimitExceeded struct {
	gitwork.LineChanges
	limit int
}

func (s *sizeLimitExceeded) Error() string {
	return fmt.Sprintf("本次变更共 %d 行（新增 %d 行，删除 %d 行），超过 %d 行上限，已跳过审查。", s.Added+s.Deleted, s.Added, s.Deleted, s.limit)
}

func (e *Engine) runReview(run store.ReviewRun) {
	var sizeSkip *sizeLimitExceeded
	var published *ocr.Result
	defer func() {
		if r := recover(); r != nil {
			ctx := context.Background()
			finished := time.Now()
			run.Status = "failed"
			run.ErrorMessage = fmt.Sprintf("panic: %v", r)
			run.FinishedAt = &finished
			_ = e.store.UpdateReviewRun(ctx, run)
			_ = e.store.SavePRSnapshot(ctx, store.PRSnapshot{
				RepoID:          run.RepoID,
				PRNumber:        run.PRNumber,
				HasTriggerLabel: true,
			})
			e.log.Error("review panic", "run_id", run.ID, "repo_id", run.RepoID, "pr_number", run.PRNumber, "panic", r)
		}
		if err := e.notify(run.ID, sizeSkip, published); err != nil {
			e.log.Warn("review notification failed", "run_id", run.ID, "error", err)
		}
		e.releaseGlobal()
		e.tryDispatch(context.Background())
	}()

	ctx := context.Background()
	mu := e.repoMutex(run.RepoID)
	mu.Lock()
	defer mu.Unlock()

	repo, client, pat, pr, baseRef, err := e.fetchPR(ctx, run.RepoID, run.PRNumber)
	if err != nil {
		e.finishUnpublished(ctx, run, repo, err)
		return
	}

	if repo.TriggerLabel == store.AutoTrigger && run.TriggerKind != "manual" &&
		(pr.HeadSHA != run.HeadSHA || (run.TriggerKind == store.TriggerBackfill && run.BaseRef != baseRef)) {
		e.finishUnpublished(ctx, run, repo, errSuperseded)
		return
	}
	if (run.TriggerKind == store.TriggerBackfill && repo.TriggerLabel != store.AutoTrigger) ||
		(repo.TriggerLabel == store.AutoTrigger && !repo.Enabled) {
		e.finishUnpublished(ctx, run, repo, errRepoChanged)
		return
	}
	run.HeadSHA = pr.HeadSHA
	run.BaseRef = baseRef
	_ = e.store.UpdateReviewRun(ctx, run)

	gs, err := e.store.GetGlobalSettings(ctx)
	if err != nil {
		e.finishUnpublished(ctx, run, repo, err)
		return
	}

	published, err = e.executeReview(ctx, repo, client, pat, gs, pr, baseRef, &run)
	if err != nil {
		// A deleted branch or a failed post can race with a merge or a push.
		// Only positive evidence from the host may suppress the original failure.
		if unpublishedStatus(err) == "failed" && run.CommentURL == "" && !errors.Is(err, errRepoChanged) {
			check, cancel := context.WithTimeout(ctx, 5*time.Second)
			currentErr := checkRevision(check, client, pat, repo, run)
			cancel()
			if currentErr != nil && unpublishedStatus(currentErr) != "failed" {
				err = currentErr
			}
		}
		sizeSkip, _ = err.(*sizeLimitExceeded)
		e.finishUnpublished(ctx, run, repo, err)
		return
	}
	finished := time.Now()
	run.FinishedAt = &finished
	run.Status = "success"
	_ = e.store.UpdateReviewRun(ctx, run)

	snap := store.PRSnapshot{
		RepoID:          repo.ID,
		PRNumber:        pr.Number,
		HasTriggerLabel: !repo.RemoveLabelAfterReview && slices.Contains(pr.Labels, repo.TriggerLabel),
	}
	if repo.RemoveLabelAfterReview {
		snap.HasTriggerLabel = false
	}
	_ = e.store.SavePRSnapshot(ctx, snap)
}

var (
	errSuperseded  = errors.New("PR head or base changed; skipped stale review")
	errRepoChanged = errors.New("repository configuration changed or disabled")
)

func unpublishedStatus(err error) string {
	if _, ok := err.(*sizeLimitExceeded); ok {
		return store.RunSkipped
	}
	switch {
	case errors.Is(err, githost.ErrPullClosed), errors.Is(err, githost.ErrPullMerged):
		return store.RunSkipped
	case errors.Is(err, errSuperseded):
		return store.RunSuperseded
	default:
		return "failed"
	}
}

func (e *Engine) finishUnpublished(ctx context.Context, run store.ReviewRun, repo store.RepoView, err error) {
	finished := time.Now()
	run.Status = unpublishedStatus(err)
	run.ErrorMessage = err.Error()
	run.FinishedAt = &finished
	if saveErr := e.store.UpdateReviewRun(ctx, run); saveErr != nil {
		e.log.Error("save review outcome", "run_id", run.ID, "err", saveErr)
	}
	if run.Status != "failed" {
		e.log.Info("review skipped", "run_id", run.ID, "status", run.Status, "reason", err)
		return
	}
	if repo.ID != 0 {
		_ = e.store.SavePRSnapshot(ctx, store.PRSnapshot{
			RepoID:          repo.ID,
			PRNumber:        run.PRNumber,
			HasTriggerLabel: true,
		})
	}
	e.log.Error("review failed", "run_id", run.ID, "repo_id", run.RepoID, "pr_number", run.PRNumber, "err", err)
}

func (e *Engine) fetchPR(ctx context.Context, repoID int64, prNumber int) (store.RepoView, *githost.Client, string, githost.PullRequest, string, error) {
	repo, err := e.store.GetRepo(ctx, repoID)
	if err != nil {
		return store.RepoView{}, nil, "", githost.PullRequest{}, "", err
	}
	host, err := e.store.GetGitHost(ctx, repo.GitHostID)
	if err != nil {
		return repo, nil, "", githost.PullRequest{}, "", err
	}
	pat, err := e.store.RepoPAT(ctx, repo.ID)
	if err != nil {
		return repo, nil, "", githost.PullRequest{}, "", err
	}
	client := githost.New(host.Kind, host.APIBaseURL, host.WebBaseURL)
	pr, err := client.GetPullRequest(ctx, pat, repo.Owner, repo.Name, prNumber)
	if err != nil {
		return repo, client, pat, githost.PullRequest{}, "", fmt.Errorf("fetch PR: %w", err)
	}
	baseRef := pr.BaseRef
	if baseRef == "" {
		baseRef = repo.DefaultBranch
	}
	return repo, client, pat, pr, baseRef, nil
}

func (e *Engine) executeReview(ctx context.Context, repo store.RepoView, client *githost.Client, pat string, gs store.GlobalSettings, pr githost.PullRequest, baseRef string, run *store.ReviewRun) (*ocr.Result, error) {
	mirrorsRoot := filepath.Join(e.cfg.DataDir, "mirrors")
	worktreesRoot := filepath.Join(e.cfg.DataDir, "worktrees")
	cloneURL := client.CloneURL(repo.Owner, repo.Name)
	ws, err := gitwork.Prepare(ctx, mirrorsRoot, worktreesRoot, cloneURL, pat, repo.ID, pr.HeadSHA, baseRef)
	if err != nil {
		return nil, err
	}
	defer gitwork.Cleanup(ws)

	fromRef := gitwork.FromRef(baseRef)
	var state store.AutoState
	if repo.TriggerLabel == store.AutoTrigger {
		state, err = e.store.AutoState(ctx, repo.ID, pr.Number)
		if err != nil {
			return nil, err
		}
		if run.TriggerKind != "manual" && run.TriggerKind != store.TriggerBackfill && state.Base == baseRef && gitwork.CanContinue(ctx, ws.WorktreeDir, state.Head, pr.HeadSHA) {
			fromRef = state.Head
		}
	}
	if gs.MaxChangedLines > 0 {
		changes, err := gitwork.ChangedLines(ctx, ws.WorktreeDir, fromRef, pr.HeadSHA)
		if err != nil {
			return nil, err
		}
		if changes.Added+changes.Deleted > gs.MaxChangedLines {
			if err := checkRevision(ctx, client, pat, repo, *run); err != nil {
				return nil, err
			}
			return nil, &sizeLimitExceeded{LineChanges: changes, limit: gs.MaxChangedLines}
		}
	}
	reviewLang := EffectiveReviewLanguage(gs, repo.ReviewLanguage)
	sel, err := ResolveLLMSelection(ctx, e.store, gs, repo, reviewLang)
	if err != nil {
		return nil, fmt.Errorf("llm: %w", err)
	}
	run.LLMProviderName = sel.ProviderName
	run.LLMModelName = sel.ModelName
	if err := e.store.UpdateReviewRun(ctx, *run); err != nil {
		return nil, err
	}

	homeDir := OCRHomeDir(e.cfg.DataDir, run.ID)
	defer func() {
		if err := os.RemoveAll(homeDir); err != nil {
			e.log.Error("ocr home cleanup", "run_id", run.ID, "dir", homeDir, "err", err)
		}
	}()

	ocrRunner := ocr.Runner{
		Binary:     e.cfg.OCRBinary,
		HomeDir:    homeDir,
		ConfigJSON: sel.ConfigJSON,
	}
	bg := BuildReviewBackground(reviewLang, pr.Title, pr.Body, e.reviewRequirement(ctx, repo))
	bgFile := ""
	if rel := strings.TrimSpace(repo.OCRBackgroundFile); rel != "" {
		if p, ok := ResolveReviewBackgroundFile(ws.WorktreeDir, rel); ok {
			bgFile = p
		} else {
			e.log.Warn("review background file unavailable; continuing without --background-file",
				"run_id", run.ID, "repo_id", repo.ID, "path", rel)
		}
	}
	result, raw, ocrErr := ocrRunner.Review(ctx, ws.WorktreeDir, fromRef, pr.HeadSHA, sel.ProviderFlag, sel.ModelFlag, repo.OCRRule, bg, bgFile)
	if ocrErr != nil && len(raw) == 0 {
		return nil, fmt.Errorf("ocr review: %w", ocrErr)
	}
	ocrDir := filepath.Join(e.cfg.DataDir, "ocr-output")
	_ = os.MkdirAll(ocrDir, 0o755)
	ocrPath := filepath.Join(ocrDir, fmt.Sprintf("run-%d.json", run.ID))
	_ = os.WriteFile(ocrPath, raw, 0o644)
	run.OCROutputPath = ocrPath

	if repo.TriggerLabel == store.AutoTrigger {
		if ocrErr != nil {
			return nil, fmt.Errorf("ocr review: %w", ocrErr)
		}
		if result.Summary.BudgetExceeded != nil && *result.Summary.BudgetExceeded {
			return nil, errors.New("ocr review: budget exceeded")
		}
		if result.Failed() || result.HasReviewWarnings() || len(raw) == 0 {
			return nil, fmt.Errorf("incomplete automatic review (status=%q warnings=%d raw=%d): check run output before retrying",
				result.Status, len(result.Warnings.Actionable()), len(raw))
		}
		return e.publishAuto(ctx, client, pat, repo, run, state, fromRef, result, reviewLang)
	}
	if shouldPostOCRResult(result, ocrErr) {
		if err := checkRevision(ctx, client, pat, repo, *run); err != nil {
			return nil, err
		}
		commentURL, postErr := e.postResult(ctx, client, pat, repo, pr, result, reviewLang)
		if postErr != nil {
			return nil, fmt.Errorf("post review: %w", postErr)
		}
		run.CommentURL = commentURL
	}

	if result.HasReviewWarnings() {
		if n := len(result.Warnings.Actionable()); n > 0 {
			return nil, fmt.Errorf("ocr review completed with %d warning(s)", n)
		}
		return nil, fmt.Errorf("ocr review completed with status %q", result.Status)
	}

	if ocrErr != nil {
		return nil, fmt.Errorf("ocr review: %w", ocrErr)
	}
	if result.Failed() {
		return nil, fmt.Errorf("ocr review completed with status %q", result.Status)
	}

	if repo.RemoveLabelAfterReview && (len(result.Comments) > 0 || IsCleanZeroFinding(result)) {
		if err := client.RemoveLabel(ctx, pat, repo.Owner, repo.Name, pr.Number, repo.TriggerLabel); err != nil {
			return nil, fmt.Errorf("remove label: %w", err)
		}
	}
	return &result, nil
}

// shouldPostOCRResult reports whether OCR output should be posted to the Pull Request.
// Total failures (status failed, or CLI error with no findings/warnings) stay off the PR.
func shouldPostOCRResult(result ocr.Result, ocrErr error) bool {
	if len(result.Comments) > 0 {
		return true
	}
	if result.Failed() {
		return false
	}
	if ocrErr != nil && !result.HasReviewWarnings() {
		return false
	}
	return true
}

func (e *Engine) postResult(ctx context.Context, client *githost.Client, pat string, repo store.RepoView, pr githost.PullRequest, result ocr.Result, lang string) (string, error) {
	cf := CommentFormat{Lang: lang, HostKind: repo.HostKind}
	wantApprove := ZeroFindingApprovalEnabled(repo, result)
	mode := repo.CommentMode
	if mode == "" {
		mode = "inline"
	}
	if mode == "comment" {
		if wantApprove {
			if _, err := client.CreatePullRequestReview(ctx, pat, repo.Owner, repo.Name, pr.Number, pr.HeadSHA, ApprovalBody(lang), "APPROVE", nil); err != nil {
				return "", fmt.Errorf("approve review: %w", err)
			}
		}
		return client.CreateIssueComment(ctx, pat, repo.Owner, repo.Name, pr.Number, AsSingleComment(result, cf))
	}
	inline, body := ForInline(result, cf)
	event := "COMMENT"
	if wantApprove {
		event = "APPROVE"
	}
	url, err := client.CreatePullRequestReview(ctx, pat, repo.Owner, repo.Name, pr.Number, pr.HeadSHA, body, event, inline)
	if err != nil {
		if !wantApprove {
			return client.CreateIssueComment(ctx, pat, repo.Owner, repo.Name, pr.Number, AsSingleComment(result, cf))
		}
		if _, err := client.CreatePullRequestReview(ctx, pat, repo.Owner, repo.Name, pr.Number, pr.HeadSHA, ApprovalBody(lang), "APPROVE", nil); err != nil {
			return "", fmt.Errorf("approve review: %w", err)
		}
		return client.CreateIssueComment(ctx, pat, repo.Owner, repo.Name, pr.Number, AsSingleComment(result, cf))
	}
	return url, nil
}

func (e *Engine) repoMutex(repoID int64) *sync.Mutex {
	v, _ := e.repoLocks.LoadOrStore(repoID, &sync.Mutex{})
	return v.(*sync.Mutex)
}

// LLMSelection is the resolved Registered LLM Provider + Model for one Review Run.
type LLMSelection struct {
	ProviderName string // display / snapshot
	ProviderKey  string
	ModelName    string
	ConfigJSON   string
	ProviderFlag string // OCR --provider (Provider Key)
	ModelFlag    string // OCR --model
}

// ResolveLLMSelection picks one pair from the effective LLM Rotation Set
// (Repo override replaces Global) for a Review Run.
func ResolveLLMSelection(ctx context.Context, st *store.Store, gs store.GlobalSettings, repo store.RepoView, language string) (LLMSelection, error) {
	pairs := gs.EffectiveLLMRotation()
	if override := repo.EffectiveLLMRotation(); len(override) > 0 {
		pairs = override
	}
	picked, err := st.PickLLMRotation(ctx, pairs)
	if err != nil {
		return LLMSelection{}, err
	}
	return buildLedgerSelection(ctx, st, picked.ProviderID, picked.ModelID, language)
}

func buildLedgerSelection(ctx context.Context, st *store.Store, providerID, modelID int64, language string) (LLMSelection, error) {
	p, err := st.GetLLMProvider(ctx, providerID)
	if err != nil {
		return LLMSelection{}, fmt.Errorf("llm provider: %w", err)
	}
	if !p.Enabled {
		return LLMSelection{}, fmt.Errorf("llm provider %q is disabled", p.Name)
	}
	m, err := st.GetLLMProviderModel(ctx, modelID)
	if err != nil {
		return LLMSelection{}, fmt.Errorf("llm model: %w", err)
	}
	if m.ProviderID != providerID {
		return LLMSelection{}, fmt.Errorf("llm model does not belong to selected provider")
	}
	if !m.Enabled {
		return LLMSelection{}, fmt.Errorf("llm model %q is disabled", m.ModelName)
	}
	apiKey, err := st.LLMProviderAPIKey(ctx, providerID)
	if err != nil {
		return LLMSelection{}, fmt.Errorf("llm api key: %w", err)
	}
	if apiKey == "" {
		return LLMSelection{}, fmt.Errorf("llm provider %q has no api key", p.Name)
	}
	configJSON, err := ocr.BuildProviderConfig(p.Kind, p.ProviderKey, apiKey, p.APIBaseURL, p.Protocol, m.ModelName, language, p.ExtraHeaders)
	if err != nil {
		return LLMSelection{}, err
	}
	return LLMSelection{
		ProviderName: p.Name,
		ProviderKey:  p.ProviderKey,
		ModelName:    m.ModelName,
		ConfigJSON:   configJSON,
		ProviderFlag: p.ProviderKey,
		ModelFlag:    m.ModelName,
	}, nil
}

// OCRHomeDir returns the per-Review-Run OCR HOME (ADR-0006).
func OCRHomeDir(dataDir string, runID int64) string {
	return filepath.Join(dataDir, "ocr-home", fmt.Sprintf("run-%d", runID))
}

// PruneOrphanOCRHomes removes leftover run-* dirs under ocr-home.
// best-effort startup cleanup; RemoveAll errors ignored, ReadDir failure is logged.
func PruneOrphanOCRHomes(ocrHomeRoot string, log *slog.Logger) {
	if log == nil {
		log = slog.Default()
	}
	entries, err := os.ReadDir(ocrHomeRoot)
	if err != nil {
		log.Warn("ocr home prune: read dir failed", "dir", ocrHomeRoot, "err", err)
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "run-") {
			continue
		}
		_ = os.RemoveAll(filepath.Join(ocrHomeRoot, e.Name()))
	}
}
