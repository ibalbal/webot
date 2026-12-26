package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/openilink/openilink-hub/internal/store"
)

const scheduleGrace = 15 * time.Minute

// Recheck the actual queued job immediately before dispatch. An already
// enqueued one-shot has no future runs but its current job remains valid.
func (s *Server) scheduleSendAuthorized(ctx context.Context, botID string) bool {
	ex, ok := ctx.Value(sendExecutionKey{}).(*sendExecution)
	if !ok || !strings.HasPrefix(ex.job.InstallationID, store.ScheduleScopePrefix) {
		return true
	}
	repo, ok := s.Store.(store.ScheduleStore)
	if !ok {
		return false
	}
	active, err := repo.ScheduleJobActive(botID, ex.job.ID, time.Now().Unix())
	return err == nil && active
}

func (s *Server) RunScheduleWorker(ctx context.Context) {
	repo, ok := s.Store.(store.ScheduleStore)
	jobs, queueOK := s.Store.(store.SendJobStore)
	if !ok || !queueOK {
		return
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		now := time.Now()
		items, err := repo.DueSchedules(now.Unix(), 100)
		if err != nil {
			slog.Error("could not load due notifications", "err", err)
		}
		for i := range items {
			if ctx.Err() != nil {
				return
			}
			err := s.dispatchSchedule(repo, jobs, &items[i], now)
			if err != nil && !errors.Is(err, store.ErrScheduleConflict) {
				slog.Error("could not schedule notification, will recheck", "schedule_id", items[i].ID, "err", err)
			}
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}

func (s *Server) dispatchSchedule(repo store.ScheduleStore, jobs store.SendJobStore, item *store.Schedule, now time.Time) error {
	if !item.Enabled || item.NextRunAt <= 0 || item.NextRunAt > now.Unix() {
		return nil
	}
	deadline := item.NextRunAt + int64(scheduleGrace/time.Second)
	expired := now.Unix() >= deadline
	var next int64
	if item.Frequency != "once" {
		// After a long outage, advance past expired dates without losing
		// today's notification if it is still inside its delivery window.
		after := now
		if expired {
			after = now.Add(-scheduleGrace)
		}
		var err error
		next, err = nextScheduleTime(item, after)
		if err != nil {
			return repo.SkipScheduleRun(item, 0, "failed", err.Error())
		}
	}
	if expired {
		return repo.SkipScheduleRun(item, next, "skipped", "已错过 15 分钟发送窗口，本次不补发")
	}
	u, err := s.Store.GetUserByID(item.UserID)
	if err != nil {
		return err
	}
	if u.Status != store.StatusActive {
		return repo.SkipScheduleRun(item, next, "skipped", "账号已停用")
	}
	b, err := s.Store.GetBot(item.BotID)
	if err != nil {
		return err
	}
	if b.UserID != item.UserID || item.Recipient == "" || item.Binding != extractBotOwnerSenderID(b) {
		return repo.SkipScheduleRun(item, 0, "failed", "微信绑定已变化，请重新确认收件人")
	}
	scope := fmt.Sprintf("%s%s:%d:%d", store.ScheduleScopePrefix, item.ID, item.Revision, item.NextRunAt)
	if err := repo.PrepareScheduleRun(item, scope, next, deadline); err != nil {
		return err
	}
	_, _, err = s.reserveSendJob(jobs, item.BotID, scope, scope, sendRequest{
		Type: "text", To: item.Recipient, Content: item.Content,
	})
	if errors.Is(err, store.ErrSendQueueFull) {
		return repo.SkipScheduleRun(item, next, "failed", "发送队列已满，本次未提交")
	}
	return err
}
