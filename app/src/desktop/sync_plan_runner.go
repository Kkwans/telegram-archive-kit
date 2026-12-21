package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"
)

type syncPlanJob struct {
	plan       SyncPlan
	target     SyncPlanTarget
	checkpoint SyncPlanCheckpoint
	runID      string
}

func (t *SyncPlanRunTarget) updateCheckpoint(c SyncPlanCheckpoint) {
	t.Cursor = c.Cursor
	t.AddedMessages = c.AddedMessages
	t.AddedMedia = c.AddedMedia
	t.Missing = c.Missing
	t.TaskID = c.TaskID
}

func finishSyncRun(run *syncRunRecord, state, message string, at time.Time) {
	run.State, run.Message, run.FinishedAt = state, message, at
	run.RetryAt = time.Time{}
	if state == "stopped" || state == "succeeded" {
		run.BlockedReason = ""
	}
	for i := range run.Targets {
		target := &run.Targets[i]
		if syncPending(target.State) {
			target.State, target.Message = state, message
			if state == "stopped" {
				target.BlockedReason = ""
			}
		}
	}
}

func advanceSyncRunTarget(run *syncRunRecord, now time.Time) {
	if slices.ContainsFunc(run.Targets, func(t SyncPlanRunTarget) bool { return syncPending(t.State) }) {
		run.State, run.BlockedReason, run.Message, run.RetryAt = "queued", "", "", time.Time{}
		run.RetryCount = 0
		return
	}
	if index := slices.IndexFunc(run.Targets, func(t SyncPlanRunTarget) bool { return t.State == "failed" }); index >= 0 {
		run.BlockedReason = run.Targets[index].BlockedReason
		message := "有聊天未同步完成"
		if len(run.Targets) == 1 {
			message = run.Targets[index].Message
		}
		finishSyncRun(run, "failed", message, now)
		return
	}
	partials := 0
	firstPartial := -1
	skipped := 0
	for i, t := range run.Targets {
		if t.State == "partial" {
			if firstPartial < 0 {
				firstPartial = i
			}
			partials++
		} else if t.State == "skipped" {
			skipped++
		}
	}
	if partials > 0 {
		run.BlockedReason = run.Targets[firstPartial].BlockedReason
		message := fmt.Sprintf("同步完成（%d 个聊天有媒体待补齐）", partials)
		if len(run.Targets) == 1 {
			message = run.Targets[firstPartial].Message
		} else if skipped > 0 {
			message = fmt.Sprintf("同步完成（%d 个聊天有媒体待补齐，已跳过 %d 个）", partials, skipped)
		}
		finishSyncRun(run, "partial", message, now)
		return
	}
	msg := "同步完成"
	if skipped > 0 {
		msg = fmt.Sprintf("同步完成（已跳过 %d 个聊天）", skipped)
	}
	finishSyncRun(run, "succeeded", msg, now)
}

func (s *SyncPlanService) loop() {
	defer close(s.done)
	ticker := time.NewTicker(syncPlanPollInterval)
	defer ticker.Stop()
	for {
		job, ctx, closing := s.advance()
		if closing {
			return
		}
		if job != nil && s.execute(ctx, *job) {
			continue
		}
		select {
		case <-ticker.C:
		case <-s.signal:
		}
	}
}

func (s *SyncPlanService) advance() (*syncPlanJob, context.Context, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	flushErr := s.flushLocked()
	if s.closing {
		return nil, nil, true
	}
	if flushErr != nil || s.active != nil {
		return nil, nil, false
	}
	now := s.now()
	state := s.state.clone()
	changed := scheduleSyncPlans(&state, now)
	for account, expires := range state.Cooldowns {
		if !now.Before(expires) {
			delete(state.Cooldowns, account)
			changed = true
		}
	}
	for i := range state.Runs {
		run := &state.Runs[i]
		// A failed state write may leave the last durable state running even
		// though the worker returned. Recover that checkpoint on the next tick.
		if run.State == "stopping" {
			finishSyncRun(run, "stopped", "执行已停止", now)
			changed = true
			continue
		}
		if run.State == "pausing" {
			run.State, run.Message, run.BlockedReason = "paused", "本轮已暂停", ""
			for i := range run.Targets {
				if syncPending(run.Targets[i].State) {
					run.Targets[i].State, run.Targets[i].Message, run.Targets[i].BlockedReason = "paused", "等待继续", ""
				}
			}
			changed = true
			continue
		}
		if run.State == "paused" {
			continue
		}
		if !syncPending(run.State) {
			continue
		}
		planIndex := state.planIndex(run.PlanID)
		if planIndex < 0 {
			finishSyncRun(run, "stopped", "同步计划已删除", now)
			changed = true
			continue
		}
		plan := &state.Plans[planIndex]
		// Older versions kept re-running downloads while the disk was full.
		if run.State == "blocked" && run.BlockedReason == SyncPlanBlockSpace {
			if targetIndex := slices.IndexFunc(run.Targets, func(t SyncPlanRunTarget) bool {
				return t.State == "blocked" && t.BlockedReason == SyncPlanBlockSpace
			}); targetIndex >= 0 {
				run.Targets[targetIndex].State = "failed"
				advanceSyncRunTarget(run, now)
				changed = true
				continue
			}
		}
		if expiry := state.Cooldowns[plan.AccountID]; now.Before(expiry) {
			if expiry.After(run.RetryAt) || run.State != "retrying" {
				run.State, run.BlockedReason, run.Message = "retrying", SyncPlanReasonFloodWait, "正在等待 Telegram 限流解除"
				if expiry.After(run.RetryAt) {
					run.RetryAt = expiry
				}
				changed = true
			}
			continue
		}
		if now.Before(run.RetryAt) && (run.State != "blocked" || !s.wakeAt.After(run.LastBlockedAt)) {
			continue
		}
		targetIndex := slices.IndexFunc(run.Targets, func(t SyncPlanRunTarget) bool { return syncPending(t.State) })
		if targetIndex < 0 {
			advanceSyncRunTarget(run, now)
			changed = true
			continue
		}
		entry := &run.Targets[targetIndex]
		at := slices.IndexFunc(plan.Targets, func(t SyncPlanTarget) bool { return t.Peer == entry.Peer })
		if at < 0 {
			finishSyncRun(run, "failed", "计划中的目标已变更", now)
			changed = true
			continue
		}
		target := plan.Targets[at]
		checkpoint := plan.Work[target.Peer]
		if checkpoint.WorkID == "" {
			checkpoint.WorkID, checkpoint.Cursor = run.ID, target.Cursor
		}
		if changed {
			if err := s.commitLocked(state); err != nil {
				return nil, nil, false
			}
		}
		ctx, cancel := context.WithCancel(context.Background())
		s.active = &syncPlanActive{id: run.ID, peer: target.Peer, cancel: cancel}
		jobPlan := cloneSyncPlan(plan.SyncPlan)
		jobPlan.ActiveRunID = run.ID
		job := &syncPlanJob{jobPlan, target, cloneSyncCheckpoint(checkpoint), run.ID}
		return job, ctx, false
	}
	if changed {
		_ = s.commitLocked(state)
	}
	return nil, nil, false
}

func scheduleSyncPlans(state *syncPlanDiskState, now time.Time) bool {
	changed := false
	for i := range state.Plans {
		plan := &state.Plans[i]
		if !plan.Enabled {
			continue
		}
		due, _ := syncPlanSlots(plan.Schedule, plan.EligibleAt, plan.LastSlot, now)
		if due.at.IsZero() {
			continue
		}
		plan.LastSlot = due.day
		if state.pendingIndex(plan.ID) < 0 {
			state.enqueue(i, "scheduled", due.at, nil)
		}
		changed = true
	}
	return changed
}

func (s *SyncPlanService) execute(ctx context.Context, job syncPlanJob) bool {
	var result SyncPlanTargetResult
	var err error
	switch {
	case s.hooks.Check == nil || s.hooks.Execute == nil:
		err = SyncPlanFailed("", "同步执行服务未初始化")
	default:
		err = s.hooks.Check(ctx, job.plan)
		if err == nil {
			err = s.markStarted(ctx, job)
		}
		if err == nil {
			result, err = s.hooks.Execute(ctx, job.plan, job.target, job.checkpoint, func(checkpoint SyncPlanCheckpoint) error {
				return s.checkpoint(job, checkpoint)
			})
		}
	}
	return s.finish(job, result, err)
}

func (s *SyncPlanService) markStarted(ctx context.Context, job syncPlanJob) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	state := s.state.clone()
	run := &state.Runs[state.runIndex(job.runID)]
	plan := &state.Plans[state.planIndex(job.plan.ID)]
	if plan.Work == nil {
		plan.Work = make(map[string]SyncPlanCheckpoint)
	}
	plan.Work[job.target.Peer] = cloneSyncCheckpoint(job.checkpoint)
	run.State, run.BlockedReason, run.Message, run.RetryAt = "running", "", "", time.Time{}
	if run.StartedAt.IsZero() {
		run.StartedAt = s.now()
	}
	index := slices.IndexFunc(run.Targets, func(t SyncPlanRunTarget) bool { return t.Peer == job.target.Peer })
	entry := &run.Targets[index]
	entry.State, entry.BlockedReason, entry.Message = "running", "", ""
	return s.commitLocked(state)
}

func (s *SyncPlanService) checkpoint(job syncPlanJob, checkpoint SyncPlanCheckpoint) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == nil || s.active.id != job.runID {
		return errors.New("同步执行已经结束")
	}
	state := s.state.clone()
	run := &state.Runs[state.runIndex(job.runID)]
	plan := &state.Plans[state.planIndex(job.plan.ID)]
	previous := plan.Work[job.target.Peer]
	if checkpoint.WorkID == "" {
		checkpoint.WorkID = previous.WorkID
	}
	if checkpoint.WorkID != previous.WorkID || checkpoint.Cursor < job.target.Cursor {
		return errors.New("无效的同步检查点")
	}
	plan.Work[job.target.Peer] = cloneSyncCheckpoint(checkpoint)
	index := slices.IndexFunc(run.Targets, func(t SyncPlanRunTarget) bool { return t.Peer == job.target.Peer })
	run.Targets[index].updateCheckpoint(checkpoint)
	retryCount := run.Targets[index].RetryCount
	maxRetries := syncPlanMaxRetries(plan.SyncPlan)
	taskID := checkpoint.TaskID
	if err := s.commitLocked(state); err != nil {
		return err
	}
	if s.hooks.TaskOutcome != nil && taskID != "" {
		s.hooks.TaskOutcome(plan.ID, run.ID, taskID, "running", retryCount, maxRetries, time.Time{}, "")
	}
	return nil
}

func syncPlanMaxRetries(plan SyncPlan) int {
	if plan.MaxRetries != nil {
		return *plan.MaxRetries
	}
	return 3
}

func (s *SyncPlanService) finish(job syncPlanJob, result SyncPlanTargetResult, runErr error) bool {
	s.mu.Lock()
	var discardPlan SyncPlan
	var discardTarget SyncPlanTarget
	var discardWork SyncPlanCheckpoint
	var outcomeFn func()
	defer func() {
		s.mu.Unlock()
		if discardWork.WorkID != "" && s.hooks.DiscardWork != nil {
			s.hooks.DiscardWork(discardPlan, discardTarget, discardWork)
		}
		if outcomeFn != nil {
			outcomeFn()
		}
	}()
	s.active.cancel()
	s.active = nil
	now := s.now()
	state := s.state.clone()
	scheduleSyncPlans(&state, now)
	run := &state.Runs[state.runIndex(job.runID)]
	plan := &state.Plans[state.planIndex(job.plan.ID)]
	index := slices.IndexFunc(run.Targets, func(t SyncPlanRunTarget) bool { return t.Peer == job.target.Peer })
	entry := &run.Targets[index]
	stopped := run.State == "stopping"
	pausing := run.State == "pausing"
	skipping := entry.State == "skipping" && !stopped
	// A failed or interrupted transfer can already have committed its workspace.
	if result.Slug != "" {
		entry.Slug = result.Slug
	}
	if result.TaskID != "" {
		entry.TaskID = result.TaskID
	}
	if runErr == nil && !pausing && !skipping && !stopped {
		at := slices.IndexFunc(plan.Targets, func(t SyncPlanTarget) bool { return t.Peer == job.target.Peer })
		target := &plan.Targets[at]
		target.Cursor = max(target.Cursor, result.Cursor)
		target.LastSuccessAt = now
		target.AddedMessages, target.AddedMedia, target.Missing = result.AddedMessages, result.AddedMedia, result.Missing
		target.TaskID = result.TaskID
		if result.Slug != "" {
			target.Slug = result.Slug
		}
		delete(plan.Work, job.target.Peer)
		if len(result.PendingMedia) > 0 {
			plan.Work[job.target.Peer] = SyncPlanCheckpoint{Cursor: target.Cursor, PendingMedia: slices.Clone(result.PendingMedia)}
		}
		*entry = SyncPlanRunTarget{
			Peer: target.Peer, Name: target.Name, Slug: target.Slug, State: "succeeded", Cursor: target.Cursor,
			LastSuccessAt: now,
			AddedMessages: target.AddedMessages, AddedMedia: target.AddedMedia, Missing: target.Missing, TaskID: target.TaskID,
		}
		run.RetryCount = 0
	}
	if skipping {
		if work, ok := plan.Work[job.target.Peer]; ok {
			discardPlan, discardTarget, discardWork = cloneSyncPlan(plan.SyncPlan), job.target, cloneSyncCheckpoint(work)
			delete(plan.Work, job.target.Peer)
		}
		taskID := entry.TaskID
		if taskID == "" {
			taskID = result.TaskID
		}
		entry.State, entry.Message, entry.BlockedReason = "skipped", "已手动跳过", ""
		advanceSyncRunTarget(run, now)
		if s.hooks.TaskOutcome != nil && taskID != "" {
			pID, rID, rc, mr := plan.ID, run.ID, entry.RetryCount, syncPlanMaxRetries(plan.SyncPlan)
			outcomeFn = func() {
				s.hooks.TaskOutcome(pID, rID, taskID, "skipped", rc, mr, time.Time{}, "已手动跳过")
			}
		}
	} else if pausing {
		run.State, run.Message, run.BlockedReason, run.RetryAt = "paused", "本轮已暂停", "", time.Time{}
		entry.State, entry.Message, entry.BlockedReason = "paused", "等待继续", ""
	} else {
		switch {
		case stopped || (!s.closing && errors.Is(runErr, context.Canceled)):
			finishSyncRun(run, "stopped", "执行已停止", now)
			if s.hooks.TaskOutcome != nil && entry.TaskID != "" {
				pID, rID, taskID, rc := plan.ID, run.ID, entry.TaskID, entry.RetryCount
				outcomeFn = func() {
					s.hooks.TaskOutcome(pID, rID, taskID, "stopped", rc, 0, time.Time{}, "执行已停止")
				}
			}
		case runErr == nil:
			advanceSyncRunTarget(run, now)
		case s.closing:
			run.State, run.Message = "queued", "客户端退出，等待从断点恢复"
			entry.State = "queued"
		case s.persistErr != nil:
			// The executor stopped at a durable checkpoint. Keep the last valid
			// state and retry the state write after the poll interval.
			return false
		default:
			applySyncRunError(&state, run, entry, plan.SyncPlan, now, runErr)
			taskID := entry.TaskID
			if taskID == "" {
				taskID = result.TaskID
			}
			if s.hooks.TaskOutcome != nil && taskID != "" {
				pID, rID, st, rc, mr, retryAt, msg := plan.ID, run.ID, entry.State, entry.RetryCount, syncPlanMaxRetries(plan.SyncPlan), run.RetryAt, entry.Message
				outcomeFn = func() {
					s.hooks.TaskOutcome(pID, rID, taskID, st, rc, mr, retryAt, msg)
				}
			}
		}
	}
	if err := s.commitLocked(state); err != nil {
		s.deferred = &state
		outcomeFn = nil
		return false
	}
	return true
}

func applySyncRunError(state *syncPlanDiskState, run *syncRunRecord, target *SyncPlanRunTarget, plan SyncPlan, now time.Time, err error) {
	var typed *syncPlanError
	if !errors.As(err, &typed) {
		var network net.Error
		if errors.As(err, &network) && network.Timeout() {
			typed = &syncPlanError{reason: SyncPlanReasonNetwork, message: "连接超时，等待重试", transient: true}
		} else {
			msg := ""
			if err != nil {
				msg = strings.TrimSpace(strings.Split(err.Error(), "\n")[0])
				if r := []rune(msg); len(r) > 160 {
					msg = string(r[:160]) + "…"
				}
			}
			if msg == "" {
				msg = "同步执行失败，请查看关联任务或重新执行"
			}
			typed = &syncPlanError{message: msg}
		}
	}
	run.BlockedReason, target.BlockedReason = typed.reason, typed.reason
	run.Message, target.Message = typed.message, typed.message
	if typed.reason == SyncPlanBlockSpace {
		target.State = "failed"
		advanceSyncRunTarget(run, now)
		return
	}
	var retryAfter time.Time
	if typed.retryAfter > 0 {
		retryAfter = now.Add(typed.retryAfter)
	}
	if typed.reason == SyncPlanReasonFloodWait && !retryAfter.IsZero() {
		if state.Cooldowns == nil {
			state.Cooldowns = make(map[string]time.Time)
		}
		if retryAfter.After(state.Cooldowns[plan.AccountID]) {
			state.Cooldowns[plan.AccountID] = retryAfter
		}
	}
	maxRetries := 3
	if plan.MaxRetries != nil {
		maxRetries = *plan.MaxRetries
	}
	// Busy and unavailable prerequisites wait for recovery. A failed execution
	// consumes the same per-chat budget as a transient network failure.
	budgeted := typed.transient || typed.reason == SyncPlanReasonMedia ||
		(typed.blocked && target.State == "running" && typed.reason != SyncPlanBlockBusy)
	if budgeted {
		if target.RetryCount >= maxRetries {
			if typed.reason == SyncPlanReasonMedia {
				target.State = "partial"
			} else {
				target.State = "failed"
			}
			target.Message = fmt.Sprintf("%s（已重试 %d 次）", typed.message, target.RetryCount)
			advanceSyncRunTarget(run, now)
			return
		}
		target.RetryCount++
	}
	switch {
	case typed.blocked:
		run.State, target.State = "blocked", "blocked"
		delay := syncPlanBlockDelay
		switch typed.reason {
		case SyncPlanBlockBusy:
			delay = syncPlanPollInterval
		case SyncPlanBlockAccount, SyncPlanBlockSession, SyncPlanBlockTarget, SyncPlanBlockReadOnly, SyncPlanBlockSpace:
			delay = 5 * time.Minute
		}
		run.LastBlockedAt, run.RetryAt = now, now.Add(delay)
	case typed.transient || typed.reason == SyncPlanReasonMedia:
		delay := time.Minute
		if target.RetryCount > 1 {
			delay = 5 * time.Minute
		}
		run.RetryCount = target.RetryCount
		run.RetryAt = now.Add(delay)
		if retryAfter.After(run.RetryAt) {
			run.RetryAt = retryAfter
		}
		run.State, target.State = "retrying", "retrying"
	case !typed.transient && (typed.reason == SyncPlanBlockTarget || typed.reason == SyncPlanReasonHistory):
		target.State = "failed"
		advanceSyncRunTarget(run, now)
	default:
		// Never let a single chat's unclassified failure cascade and abort
		// all remaining queued chats in the same plan run.
		target.State = "failed"
		advanceSyncRunTarget(run, now)
	}
}
