package schedule

import (
	"sort"
	"time"

	"dutyBot/internal/store"
)

const DateLayout = "2006-01-02"

type Day struct {
	Date   time.Time
	Member *store.Member
}

func Finalize(chat *store.Chat, today time.Time) *store.Member {
	todayKey := today.Format(DateLayout)
	for date, duties := range chat.Duties {
		if date >= todayKey {
			continue
		}
		for i := range duties {
			if duties[i].Status == "scheduled" {
				duties[i].Status = "completed"
			}
		}
		chat.Duties[date] = duties
	}
	for _, duty := range chat.Duties[todayKey] {
		if credited(duty.Status) {
			return chat.Members[duty.UserID]
		}
	}
	member := pick(chat, today, creditedCounts(chat), lastDuties(chat))
	if member != nil {
		chat.Duties[todayKey] = append(chat.Duties[todayKey], store.Duty{UserID: member.UserID, Status: "scheduled"})
	}
	return member
}

func Preview(chat *store.Chat, from time.Time, days int) []Day {
	counts, last := creditedCounts(chat), lastDuties(chat)
	result := make([]Day, 0, days)
	for i := 0; i < days; i++ {
		date := from.AddDate(0, 0, i)
		var member *store.Member
		for _, duty := range chat.Duties[date.Format(DateLayout)] {
			if credited(duty.Status) {
				member = chat.Members[duty.UserID]
				break
			}
		}
		if member == nil {
			member = pick(chat, date, counts, last)
			if member != nil {
				counts[member.UserID]++
				last[member.UserID] = date
			}
		}
		result = append(result, Day{Date: date, Member: member})
	}
	return result
}

func pick(chat *store.Chat, date time.Time, counts map[int64]int, last map[int64]time.Time) *store.Member {
	candidates := make([]*store.Member, 0, len(chat.Members))
	for _, member := range chat.Members {
		if member.Active && !absent(chat, member.UserID, date) && !missedOn(chat, member.UserID, date) {
			candidates = append(candidates, member)
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if counts[a.UserID] != counts[b.UserID] {
			return counts[a.UserID] < counts[b.UserID]
		}
		if !last[a.UserID].Equal(last[b.UserID]) {
			return last[a.UserID].Before(last[b.UserID])
		}
		return a.UserID < b.UserID
	})
	if len(candidates) == 0 {
		return nil
	}
	return candidates[0]
}

func missedOn(chat *store.Chat, userID int64, date time.Time) bool {
	for _, duty := range chat.Duties[date.Format(DateLayout)] {
		if duty.UserID == userID && duty.Status == "missed" {
			return true
		}
	}
	return false
}

func absent(chat *store.Chat, userID int64, date time.Time) bool {
	key := date.Format(DateLayout)
	for _, absence := range chat.Absences {
		if absence.UserID == userID && absence.From <= key && key <= absence.To {
			return true
		}
	}
	return false
}

func creditedCounts(chat *store.Chat) map[int64]int {
	counts := make(map[int64]int)
	for _, duties := range chat.Duties {
		for _, duty := range duties {
			if credited(duty.Status) {
				counts[duty.UserID]++
			}
		}
	}
	return counts
}

func credited(status string) bool {
	return status == "scheduled" || status == "completed"
}

func lastDuties(chat *store.Chat) map[int64]time.Time {
	last := make(map[int64]time.Time)
	for date, duties := range chat.Duties {
		parsed, err := time.Parse(DateLayout, date)
		if err != nil {
			continue
		}
		for _, duty := range duties {
			if parsed.After(last[duty.UserID]) {
				last[duty.UserID] = parsed
			}
		}
	}
	return last
}
