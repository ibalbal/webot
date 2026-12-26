package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	_ "time/tzdata" // Minimal server images may not ship the IANA database.
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/openilink/openilink-hub/internal/auth"
	"github.com/openilink/openilink-hub/internal/store"
)

const defaultScheduleTimezone = "Asia/Kuala_Lumpur"

func (s *Server) registerScheduleRoutes(protected *http.ServeMux) {
	const path = "/api/bots/{id}/schedules"
	for _, method := range []string{"GET", "POST"} {
		protected.HandleFunc(method+" "+path, s.handleSchedule)
	}
	for _, method := range []string{"PUT", "PATCH", "DELETE"} {
		protected.HandleFunc(method+" "+path+"/{scheduleID}", s.handleSchedule)
	}
}

type scheduleInput struct {
	Name      string `json:"name"`
	Content   string `json:"content"`
	To        string `json:"to"`
	Frequency string `json:"frequency"`
	Date      string `json:"date"`
	Time      string `json:"time"`
	Weekday   *int   `json:"weekday"`
	Timezone  string `json:"timezone"`
	Enabled   *bool  `json:"enabled"`
}

func decodeSchedule(w http.ResponseWriter, r *http.Request, out any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	d.DisallowUnknownFields()
	if d.Decode(out) != nil || d.Decode(new(any)) != io.EOF {
		jsonError(w, "请提交一条有效的定时通知配置", 400)
		return false
	}
	return true
}

func (in scheduleInput) apply(s *store.Schedule, bot *store.Bot) error {
	s.Name, s.Content = strings.TrimSpace(in.Name), in.Content
	if s.Name == "" || utf8.RuneCountInString(s.Name) > 80 {
		return errors.New("通知名称须为 1 至 80 个字符")
	}
	if strings.TrimSpace(s.Content) == "" || utf8.RuneCountInString(s.Content) > 4000 {
		return errors.New("通知正文须为 1 至 4000 个字符")
	}
	if len(in.To) > 512 || strings.IndexFunc(in.To, func(c rune) bool { return unicode.IsSpace(c) || unicode.IsControl(c) }) >= 0 {
		return errors.New("收件人 ID 无效，请勿输入昵称或空格")
	}
	s.Binding = extractBotOwnerSenderID(bot)
	if bot.Provider == "ilink" && s.Binding == "" {
		return errors.New("请先扫码绑定微信账号")
	}
	s.To, s.Recipient = in.To, in.To
	if s.Recipient == "" {
		s.Recipient = s.Binding
	}
	if s.Recipient == "" {
		return errors.New("请指定收件人 ID")
	}
	s.Frequency, s.Date, s.Time, s.Timezone = in.Frequency, "", in.Time, in.Timezone
	if s.Timezone == "" {
		s.Timezone = defaultScheduleTimezone
	}
	s.Weekday = 0
	switch s.Frequency {
	case "once":
		s.Date = in.Date
	case "weekly":
		if in.Weekday == nil || *in.Weekday < 0 || *in.Weekday > 6 {
			return errors.New("请选择每周执行的星期（0 为周日，6 为周六）")
		}
		s.Weekday = *in.Weekday
	case "daily", "weekdays":
	default:
		return errors.New("不支持此重复规则")
	}
	if in.Enabled != nil {
		s.Enabled = *in.Enabled
	}
	return nil
}

// Use local calendar dates, not 24-hour durations. A DST gap is skipped for
// repeating rules, and a folded local time produces at most one run per date.
func nextScheduleTime(s *store.Schedule, after time.Time) (int64, error) {
	if len(s.Timezone) > 100 || s.Timezone == "Local" || s.Timezone == "" {
		return 0, errors.New("请使用有效的 IANA 时区")
	}
	loc, err := time.LoadLocation(s.Timezone)
	if err != nil {
		return 0, errors.New("请使用有效的 IANA 时区")
	}
	clock, err := time.Parse("15:04", s.Time)
	if err != nil || clock.Format("15:04") != s.Time {
		return 0, errors.New("时间格式须为 HH:mm")
	}
	if s.Frequency == "once" {
		const layout = "2006-01-02 15:04"
		input := s.Date + " " + s.Time
		at, err := time.ParseInLocation(layout, input, loc)
		if err != nil || at.Format(layout) != input || !at.After(after) {
			return 0, errors.New("请在所选时区设置有效的未来日期与时间")
		}
		return at.Unix(), nil
	}
	year, month, day := after.In(loc).Date()
	// Include the following week if this week's selected time does not exist.
	for i := 0; i <= 14; i++ {
		at := time.Date(year, month, day+i, clock.Hour(), clock.Minute(), 0, 0, loc)
		if !at.After(after) || at.Hour() != clock.Hour() || at.Minute() != clock.Minute() {
			continue
		}
		switch s.Frequency {
		case "daily":
		case "weekdays":
			if at.Weekday() == time.Saturday || at.Weekday() == time.Sunday {
				continue
			}
		case "weekly":
			if int(at.Weekday()) != s.Weekday {
				continue
			}
		default:
			return 0, errors.New("不支持此重复规则")
		}
		return at.Unix(), nil
	}
	return 0, errors.New("无法计算下次执行时间")
}

func scheduleError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		jsonError(w, "找不到定时任务", 404)
	case errors.Is(err, store.ErrScheduleConflict):
		jsonError(w, "任务状态已变化，请刷新后重试", 409)
	default:
		jsonError(w, "定时任务读写失败", 500)
	}
}

func (s *Server) handleSchedule(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	userID := auth.UserIDFromContext(r.Context())
	b, err := s.Store.GetBot(r.PathValue("id"))
	if err != nil || b.UserID != userID {
		jsonError(w, "not found", 404)
		return
	}
	repo, ok := s.Store.(store.ScheduleStore)
	if !ok {
		jsonError(w, "定时通知存储不可用", 501)
		return
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		items, err := repo.ListSchedules(userID, b.ID)
		if err != nil {
			scheduleError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"items": items})
		return
	}
	now := time.Now()
	item := &store.Schedule{ID: uuid.NewString(), BotID: b.ID, UserID: userID, Enabled: true, CreatedAt: now.Unix()}
	if r.Method != http.MethodPost {
		item, err = repo.GetSchedule(userID, b.ID, r.PathValue("scheduleID"))
		if err != nil {
			scheduleError(w, err)
			return
		}
	}
	switch r.Method {
	case http.MethodDelete:
		if err := repo.DeleteSchedule(userID, b.ID, item.ID); err != nil {
			scheduleError(w, err)
			return
		}
		jsonOK(w)
		return
	case http.MethodPatch:
		var toggle struct {
			Enabled *bool `json:"enabled"`
		}
		if !decodeSchedule(w, r, &toggle) {
			return
		}
		if toggle.Enabled == nil {
			jsonError(w, "请选择启用或停用", 400)
			return
		}
		if *toggle.Enabled && item.Binding != extractBotOwnerSenderID(b) {
			jsonError(w, "绑定的微信已变化，请编辑任务并重新确认收件人", 409)
			return
		}
		if *toggle.Enabled && item.Enabled {
			writeJSON(w, 200, item)
			return
		}
		item.Enabled = *toggle.Enabled
	default:
		var input scheduleInput
		if !decodeSchedule(w, r, &input) {
			return
		}
		if err := input.apply(item, b); err != nil {
			jsonError(w, err.Error(), 400)
			return
		}
	}
	item.NextRunAt = 0
	if item.Enabled || r.Method != http.MethodPatch {
		next, err := nextScheduleTime(item, now)
		if err != nil {
			jsonError(w, err.Error(), 400)
			return
		}
		if item.Enabled {
			item.NextRunAt = next
		}
	}
	item.UpdatedAt = now.Unix()
	if r.Method == http.MethodPost {
		err = repo.CreateSchedule(item)
	} else {
		err = repo.UpdateSchedule(item)
	}
	if err != nil {
		scheduleError(w, err)
		return
	}
	saved, err := repo.GetSchedule(userID, b.ID, item.ID)
	if err != nil {
		scheduleError(w, err)
		return
	}
	writeJSON(w, 200, saved)
}
