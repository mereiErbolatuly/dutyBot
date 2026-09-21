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

type planningState struct {
	lastAssignedUserID int64
	lastDutyByUser     map[int64]string
}

// Finalize closes old duties and fixes today's assignment. Historical duty
// counts never influence the rotation.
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
	if member := creditedMember(chat, today); member != nil {
		return member
	}
	state := stateFromHistory(chat)
	member := pick(chat, today, state)
	if member != nil {
		chat.Duties[todayKey] = append(chat.Duties[todayKey], store.Duty{UserID: member.UserID, Status: "scheduled"})
	}
	return member
}

// Preview simulates future days without changing the chat or rebuilding the
// queue from duty totals.
func Preview(chat *store.Chat, from time.Time, days int) []Day {
	state := stateFromHistory(chat)
	result := make([]Day, 0, days)
	for i := 0; i < days; i++ {
		date := from.AddDate(0, 0, i)
		member := creditedMember(chat, date)
		if member == nil {
			member = pick(chat, date, state)
		} else {
			recordAssignment(state, member.UserID, date)
		}
		result = append(result, Day{Date: date, Member: member})
	}
	return result
}

func pick(chat *store.Chat, date time.Time, state *planningState) *store.Member {
	members := activeMembers(chat)
	if len(members) == 0 {
		return nil
	}
	if member := returnedMember(chat, members, date, state); member != nil {
		recordAssignment(state, member.UserID, date)
		return member
	}
	start := nextIndex(members, state.lastAssignedUserID)
	if state.lastAssignedUserID != 0 && members[start].UserID == state.lastAssignedUserID {
		start = (start + 1) % len(members)
	}
	for offset := 0; offset < len(members); offset++ {
		member := members[(start+offset)%len(members)]
		if available(chat, member.UserID, date) {
			recordAssignment(state, member.UserID, date)
			return member
		}
	}
	return nil
}

// returnedMember gives one nearest duty to somebody who has come back after
// an absence. Once that duty is recorded, the absence creates no further debt.
func returnedMember(chat *store.Chat, members []*store.Member, date time.Time, state *planningState) *store.Member {
	dateKey := date.Format(DateLayout)
	for _, member := range members {
		if !available(chat, member.UserID, date) {
			continue
		}
		latestEndedAbsence := ""
		for _, absence := range chat.Absences {
			if absence.UserID == member.UserID && absence.To < dateKey && absence.To > latestEndedAbsence {
				latestEndedAbsence = absence.To
			}
		}
		if latestEndedAbsence != "" && state.lastDutyByUser[member.UserID] <= latestEndedAbsence {
			return member
		}
	}
	return nil
}

func activeMembers(chat *store.Chat) []*store.Member {
	members := make([]*store.Member, 0, len(chat.Members))
	for _, member := range chat.Members {
		if member.Active {
			members = append(members, member)
		}
	}
	sort.Slice(members, func(i, j int) bool {
		if members[i].JoinedAt != members[j].JoinedAt {
			return members[i].JoinedAt < members[j].JoinedAt
		}
		return members[i].UserID < members[j].UserID
	})
	return members
}

func stateFromHistory(chat *store.Chat) *planningState {
	state := &planningState{lastDutyByUser: make(map[int64]string)}
	latestDate := ""
	for date, duties := range chat.Duties {
		for _, duty := range duties {
			if !credited(duty.Status) {
				continue
			}
			if date > state.lastDutyByUser[duty.UserID] {
				state.lastDutyByUser[duty.UserID] = date
			}
			if date >= latestDate {
				latestDate = date
				state.lastAssignedUserID = duty.UserID
			}
		}
	}
	return state
}

func recordAssignment(state *planningState, userID int64, date time.Time) {
	dateKey := date.Format(DateLayout)
	state.lastAssignedUserID = userID
	if dateKey > state.lastDutyByUser[userID] {
		state.lastDutyByUser[userID] = dateKey
	}
}

func nextIndex(members []*store.Member, userID int64) int {
	for i, member := range members {
		if member.UserID == userID {
			return i
		}
	}
	return 0
}

func creditedMember(chat *store.Chat, date time.Time) *store.Member {
	for _, duty := range chat.Duties[date.Format(DateLayout)] {
		if credited(duty.Status) {
			return chat.Members[duty.UserID]
		}
	}
	return nil
}

func available(chat *store.Chat, userID int64, date time.Time) bool {
	return !absent(chat, userID, date) && !missedOn(chat, userID, date)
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

func credited(status string) bool {
	return status == "scheduled" || status == "completed"
}
