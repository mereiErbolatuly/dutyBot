package bot

import (
	"context"
	"fmt"
	"html"
	"slices"
	"strconv"
	"strings"
	"time"

	"dutyBot/internal/schedule"
	"dutyBot/internal/store"
)

const cleaningReminderHour = 9
const cleaningIntervalDays = 14
const cleaningHistoryLimit = 5

func (b *Bot) handleCleaning(ctx context.Context, chatID int64, cleaning *store.CleaningSchedule, command, args string, today time.Time) (string, bool) {
	switch command {
	case "clean_start", "clean_postpone", "cleaning", "clean_report":
	default:
		return "", false
	}

	advanceCleaning(cleaning, today)
	switch command {
	case "cleaning":
		if cleaning.Date == "" {
			return "Уборка ещё не назначена. Используйте /clean_start ГГГГ-ММ-ДД.", true
		}
		if cleaning.Date < today.Format(schedule.DateLayout) {
			return fmt.Sprintf("Уборка на %s ожидает переноса. Используйте /clean_postpone.", cleaning.Date), true
		}
		c, err := b.store.Get(ctx, chatID)
		if err != nil {
			b.log.Error("load cleaning roster", "error", err)
			return "Не удалось получить данные. Попробуйте еще раз.", true
		}
		assignments, count := planCleaning(c, cleaning.Date, cleaning.Round)
		return cleaningText("Ближайшая уборка", cleaning.Date, assignments, count), true
	case "clean_report":
		return cleaningReport(cleaning.History), true
	case "clean_start":
		if cleaning.Date != "" {
			return "График уже запущен. Для переноса используйте /clean_postpone.", true
		}
		date, err := time.ParseInLocation(schedule.DateLayout, args, today.Location())
		if err != nil || date.Before(today) || date.Weekday() != time.Wednesday {
			return "Укажите сегодняшнюю или будущую среду: /clean_start ГГГГ-ММ-ДД", true
		}
		resetCleaningDate(cleaning, date)
	case "clean_postpone":
		if cleaning.Date == "" {
			return "Сначала назначьте первую уборку: /clean_start ГГГГ-ММ-ДД.", true
		}
		weeks := 1
		if args != "" {
			value, err := strconv.Atoi(args)
			if err != nil || value < 1 || value > 52 {
				return "Укажите число недель от 1 до 52: /clean_postpone 2", true
			}
			weeks = value
		}
		date, err := time.ParseInLocation(schedule.DateLayout, cleaning.Date, today.Location())
		if err != nil {
			b.log.Error("parse cleaning date", "error", err)
			return "Не удалось прочитать дату уборки.", true
		}
		moveCleaning(cleaning, date, today, weeks)
	}
	if err := b.store.SaveCleaning(ctx, chatID, *cleaning, nil); err != nil {
		b.log.Error("save cleaning schedule", "error", err)
		return "Не удалось сохранить изменения. Попробуйте еще раз.", true
	}
	return "✅ Ближайшая уборка в среду, " + cleaning.Date + ". /cleaning", true
}

func moveCleaning(cleaning *store.CleaningSchedule, date, today time.Time, weeks int) {
	if date.Before(today) {
		daysToWednesday := int(time.Wednesday) - int(today.Weekday())
		if daysToWednesday <= 0 {
			daysToWednesday += 7
		}
		date = today.AddDate(0, 0, daysToWednesday+7*(weeks-1))
	} else {
		date = date.AddDate(0, 0, 7*weeks)
	}
	resetCleaningDate(cleaning, date)
}

func resetCleaningDate(cleaning *store.CleaningSchedule, date time.Time) {
	cleaning.Date = date.Format(schedule.DateLayout)
	cleaning.EveQueued = false
	cleaning.DayQueued = false
	cleaning.Assignments = nil
}

func advanceCleaning(cleaning *store.CleaningSchedule, today time.Time) bool {
	if len(cleaning.Assignments) == 0 || cleaning.Date >= today.Format(schedule.DateLayout) {
		return false
	}
	date, err := time.ParseInLocation(schedule.DateLayout, cleaning.Date, today.Location())
	if err != nil {
		return false
	}
	record := store.CleaningRecord{Date: cleaning.Date, Assignments: cleaning.Assignments}
	history := append([]store.CleaningRecord{record}, cleaning.History...)
	cleaning.History = history[:min(len(history), cleaningHistoryLimit)]
	cleaning.Round++
	resetCleaningDate(cleaning, date.AddDate(0, 0, cleaningIntervalDays))
	return true
}

func planCleaning(c *store.Chat, date string, round int) ([]store.CleaningAssignment, int) {
	absent := make(map[int64]bool)
	for _, absence := range c.Absences {
		if absence.From <= date && date <= absence.To {
			absent[absence.UserID] = true
		}
	}
	available := make([]*store.Member, 0, len(c.Members))
	for _, member := range c.Members {
		if member.Active && member.JoinedAt <= date && !absent[member.UserID] {
			available = append(available, member)
		}
	}
	if len(available) < 5 {
		return nil, len(available)
	}
	slices.SortFunc(available, func(a, b *store.Member) int {
		if order := strings.Compare(a.JoinedAt, b.JoinedAt); order != 0 {
			return order
		}
		if a.UserID < b.UserID {
			return -1
		}
		if a.UserID > b.UserID {
			return 1
		}
		return 0
	})
	zones := []string{"түпкі комната", "санузель 2", "ортаңғы комната + балкон", "прихожка", "санузель 1", "кухня"}
	if len(available) == 5 && round%2 == 0 {
		zones = slices.Replace(zones, 0, 2, zones[0]+" + "+zones[1])
	} else if len(available) == 5 {
		zones = slices.Replace(zones, 3, 5, zones[3]+" + "+zones[4])
	}
	assignments := make([]store.CleaningAssignment, 0, len(zones))
	for index, zone := range zones {
		member := available[(index+round)%len(available)]
		name := member.Name
		if name == "" {
			name = member.Username
		}
		if name == "" {
			name = strconv.FormatInt(member.UserID, 10)
		}
		if runes := []rune(name); len(runes) > 40 {
			name = string(runes[:39]) + "…"
		}
		assignments = append(assignments, store.CleaningAssignment{
			UserID: member.UserID, Name: name, Username: member.Username, Zone: zone,
		})
	}
	return assignments, len(available)
}

func cleaningText(title, date string, assignments []store.CleaningAssignment, count int) string {
	header := fmt.Sprintf("🧽 <b>%s · %s</b>", title, date)
	if len(assignments) == 0 {
		return fmt.Sprintf("%s\nДоступно %d из 6, нужно минимум 5. Для переноса используйте /clean_postpone.", header, count)
	}
	return header + assignmentLines(assignments, true)
}

func cleaningReport(history []store.CleaningRecord) string {
	if len(history) == 0 {
		return "В истории пока нет уборок."
	}
	out := strings.Builder{}
	out.WriteString("<b>Последние уборки по графику</b>")
	for _, record := range history {
		fmt.Fprintf(&out, "\n\n<b>%s</b>", record.Date)
		out.WriteString(assignmentLines(record.Assignments, false))
	}
	return out.String()
}

func assignmentLines(assignments []store.CleaningAssignment, notify bool) string {
	out := strings.Builder{}
	for _, assignment := range assignments {
		label := assignment.Name
		if notify && assignment.Username != "" {
			label = "@" + assignment.Username
		}
		label = html.EscapeString(label)
		if notify {
			label = fmt.Sprintf(`<a href="tg://user?id=%d">%s</a>`, assignment.UserID, label)
		}
		fmt.Fprintf(&out, "\n• %s — %s", assignment.Zone, label)
	}
	return out.String()
}

func (b *Bot) checkCleanings(ctx context.Context, now time.Time) {
	today := day(now)
	remindersDue := now.Hour() >= cleaningReminderHour
	chatIDs, err := b.store.CleaningCandidates(ctx, today.Format(schedule.DateLayout), today.AddDate(0, 0, 1).Format(schedule.DateLayout), remindersDue)
	if err != nil {
		b.log.Error("list cleaning reminders", "error", err)
		return
	}
	for _, chatID := range chatIDs {
		b.mu.Lock()
		settings, err := b.store.Settings(ctx, chatID)
		if err == nil {
			b.checkCleaning(ctx, chatID, settings, today, remindersDue)
		} else {
			b.log.Error("load cleaning settings", "error", err)
		}
		b.mu.Unlock()
	}
}

// checkCleaning is serialized with commands by b.mu. The schedule and its
// reminder are saved together before the delivery loop sees either change.
func (b *Bot) checkCleaning(ctx context.Context, chatID int64, settings store.ChatSettings, today time.Time, remindersDue bool) {
	cleaning := settings.Cleaning
	if advanceCleaning(&cleaning, today) {
		if err := b.store.SaveCleaning(ctx, chatID, cleaning, nil); err != nil {
			b.log.Error("advance cleaning schedule", "error", err)
			return
		}
	}
	if !remindersDue || settings.TopicID == 0 {
		return
	}
	isToday := cleaning.Date == today.Format(schedule.DateLayout)
	isTomorrow := cleaning.Date == today.AddDate(0, 0, 1).Format(schedule.DateLayout)
	if !isToday && (!isTomorrow || cleaning.EveQueued) {
		return
	}

	c, err := b.store.Get(ctx, chatID)
	if err != nil {
		b.log.Error("load cleaning roster", "error", err)
		return
	}
	assignments, count := planCleaning(c, cleaning.Date, cleaning.Round)
	title := "Завтра уборка"
	kind := store.CleaningEveNotice
	if isToday {
		kind = store.CleaningDayNotice
		title = "Сегодня уборка"
		if !slices.Equal(assignments, cleaning.Assignments) {
			if cleaning.DayQueued {
				title = "Обновление уборки на сегодня"
			}
			cleaning.Assignments = assignments
			cleaning.DayQueued = false
		}
		if cleaning.DayQueued {
			return
		}
		cleaning.DayQueued = true
	} else {
		cleaning.EveQueued = true
	}
	notice := store.Notification{
		Kind:      kind,
		Date:      cleaning.Date,
		Text:      cleaningText(title, cleaning.Date, assignments, count),
		ExpiresAt: today.AddDate(0, 0, 1),
	}
	if err := b.store.SaveCleaning(ctx, chatID, cleaning, &notice); err != nil {
		b.log.Error("queue cleaning reminder", "error", err)
	}
}
