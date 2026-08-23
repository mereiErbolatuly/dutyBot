package schedule

import (
	"testing"
	"time"

	"dutyBot/internal/store"
)

func TestPreviewIsBalanced(t *testing.T) {
	c := testChat(1, 2, 3, 4, 5, 6)
	days := Preview(c, date("2026-08-01"), 60)
	counts := map[int64]int{}
	for _, d := range days {
		if d.Member == nil {
			t.Fatal("unexpected empty day")
		}
		counts[d.Member.UserID]++
	}
	for id := int64(1); id <= 6; id++ {
		if counts[id] != 10 {
			t.Fatalf("member %d got %d duties, want 10", id, counts[id])
		}
	}
}

func TestAbsenceIsSkippedAndMemberCatchesUp(t *testing.T) {
	c := testChat(1, 2, 3)
	c.Absences = []store.Absence{{UserID: 1, From: "2026-08-01", To: "2026-08-06"}}
	days := Preview(c, date("2026-08-01"), 15)
	for _, d := range days[:6] {
		if d.Member.UserID == 1 {
			t.Fatalf("absent member assigned on %s", d.Date)
		}
	}
	counts := map[int64]int{}
	for _, d := range days {
		counts[d.Member.UserID]++
	}
	if counts[1] < counts[2] || counts[1] < counts[3] {
		t.Fatalf("returning member did not catch up: %#v", counts)
	}
}

func TestMissedDutyGetsReplacementAndNoCredit(t *testing.T) {
	c := testChat(1, 2)
	today := date("2026-08-01")
	first := Finalize(c, today)
	c.Duties["2026-08-01"][0].Status = "missed"
	replacement := Finalize(c, today)
	if replacement == nil || replacement.UserID == first.UserID {
		t.Fatalf("replacement = %#v, first = %#v", replacement, first)
	}
	next := Preview(c, today.AddDate(0, 0, 1), 1)[0].Member
	if next.UserID != first.UserID {
		t.Fatalf("member who missed should catch up, got %d", next.UserID)
	}
}

func TestAllAbsentReturnsEmptyDay(t *testing.T) {
	c := testChat(1, 2)
	c.Absences = []store.Absence{
		{UserID: 1, From: "2026-08-01", To: "2026-08-01"},
		{UserID: 2, From: "2026-08-01", To: "2026-08-01"},
	}
	if got := Finalize(c, date("2026-08-01")); got != nil {
		t.Fatalf("got %#v, want nil", got)
	}
}

func TestCancelledTodayIsReassigned(t *testing.T) {
	c := testChat(1, 2)
	c.Duties["2026-08-01"] = []store.Duty{{UserID: 1, Status: "cancelled"}}
	c.Absences = []store.Absence{{UserID: 1, From: "2026-08-01", To: "2026-08-01"}}
	got := Finalize(c, date("2026-08-01"))
	if got == nil || got.UserID != 2 {
		t.Fatalf("got %#v, want member 2", got)
	}
}

func testChat(ids ...int64) *store.Chat {
	c := &store.Chat{Members: map[int64]*store.Member{}, Duties: map[string][]store.Duty{}}
	for _, id := range ids {
		c.Members[id] = &store.Member{UserID: id, Name: "member", Active: true}
	}
	return c
}

func date(value string) time.Time {
	t, err := time.Parse(DateLayout, value)
	if err != nil {
		panic(err)
	}
	return t
}
