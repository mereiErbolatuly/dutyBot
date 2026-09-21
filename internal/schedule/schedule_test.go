package schedule

import (
	"testing"
	"time"

	"dutyBot/internal/store"
)

func FuzzScheduleScenarios(f *testing.F) {
	f.Add(uint8(0))
	f.Fuzz(func(t *testing.T, _ uint8) {
		testFixedRotation(t)
		testReturnGetsOneNearestDuty(t)
		testHistoricalCountsAreIgnored(t)
		testAllAbsentReturnsEmptyDay(t)
		testPreviewDoesNotMutateChat(t)
	})
}

func testFixedRotation(t *testing.T) {
	c := testChat(1, 2, 3)
	days := Preview(c, date("2026-08-01"), 6)
	want := []int64{1, 2, 3, 1, 2, 3}
	for i, expectedUserID := range want {
		if days[i].Member == nil || days[i].Member.UserID != expectedUserID {
			t.Fatalf("day %d user = %#v, want %d", i+1, days[i].Member, expectedUserID)
		}
	}
}

func testReturnGetsOneNearestDuty(t *testing.T) {
	c := testChat(1, 2, 3)
	c.Absences = []store.Absence{{UserID: 1, From: "2026-08-01", To: "2026-08-03"}}
	days := Preview(c, date("2026-08-01"), 7)
	want := []int64{2, 3, 2, 1, 2, 3, 1}
	for i, expectedUserID := range want {
		if days[i].Member == nil || days[i].Member.UserID != expectedUserID {
			t.Fatalf("day %d user = %#v, want %d", i+1, days[i].Member, expectedUserID)
		}
	}
}

func testHistoricalCountsAreIgnored(t *testing.T) {
	c := testChat(1, 2, 3)
	c.Duties["2026-07-28"] = []store.Duty{{UserID: 1, Status: "completed"}}
	c.Duties["2026-07-29"] = []store.Duty{{UserID: 1, Status: "completed"}}
	c.Duties["2026-07-30"] = []store.Duty{{UserID: 1, Status: "completed"}}
	c.Duties["2026-07-31"] = []store.Duty{{UserID: 3, Status: "completed"}}
	got := Preview(c, date("2026-08-01"), 1)[0].Member
	if got == nil || got.UserID != 1 {
		t.Fatalf("next user = %#v, want member 1 despite historical count", got)
	}
}

func testAllAbsentReturnsEmptyDay(t *testing.T) {
	c := testChat(1, 2)
	c.Absences = []store.Absence{
		{UserID: 1, From: "2026-08-01", To: "2026-08-01"},
		{UserID: 2, From: "2026-08-01", To: "2026-08-01"},
	}
	if got := Finalize(c, date("2026-08-01")); got != nil {
		t.Fatalf("got %#v, want nil", got)
	}
}

func testPreviewDoesNotMutateChat(t *testing.T) {
	c := testChat(1, 2)
	Preview(c, date("2026-08-01"), 7)
	if len(c.Duties) != 0 {
		t.Fatalf("preview persisted duties: %#v", c.Duties)
	}
}

func testChat(ids ...int64) *store.Chat {
	c := &store.Chat{Members: map[int64]*store.Member{}, Duties: map[string][]store.Duty{}}
	for _, id := range ids {
		c.Members[id] = &store.Member{UserID: id, Name: "member", Active: true, JoinedAt: "2026-01-01"}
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
