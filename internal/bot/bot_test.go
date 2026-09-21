package bot

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"dutyBot/internal/store"
)

func FuzzBotScenarios(f *testing.F) {
	f.Add(uint8(0))
	f.Fuzz(func(t *testing.T, _ uint8) {
		testReadCommandsDoNotMutateChat(t)
		testReportShowsCurrentMonthBeforePreviousMonth(t)
		testReportOmitsMonthsWithoutData(t)
		testDoneAndMissCommandsAreDisabled(t)
	})
}

func testReadCommandsDoNotMutateChat(t *testing.T) {
	today := mustDate(t, "2026-08-28")
	chat := &store.Chat{
		Title: "test",
		Members: map[int64]*store.Member{
			1: {UserID: 1, Name: "Alice", Active: true, JoinedAt: "2026-08-01"},
			2: {UserID: 2, Name: "Bob", Active: true, JoinedAt: "2026-08-02"},
		},
		Absences:  []store.Absence{{ID: 1, UserID: 2, From: "2026-09-01", To: "2026-09-02"}},
		Duties:    map[string][]store.Duty{"2026-08-27": {{UserID: 1, Status: "scheduled"}}},
		NextAbsID: 2,
	}
	want := chatJSON(t, chat)

	_ = members(chat)
	_ = todayText(chat, today)
	_ = weekText(chat, today)
	_ = absences(chat, 2)
	_ = report(chat, today)

	if got := chatJSON(t, chat); got != want {
		t.Fatalf("read commands mutated chat\nbefore: %s\nafter:  %s", want, got)
	}
}

func testReportShowsCurrentMonthBeforePreviousMonth(t *testing.T) {
	today := mustDate(t, "2026-08-28")
	chat := &store.Chat{
		Members: map[int64]*store.Member{
			1: {UserID: 1, Name: "Alice", Active: true},
		},
		Duties: map[string][]store.Duty{
			"2026-06-30": {{UserID: 1, Status: "completed"}},
			"2026-07-31": {{UserID: 1, Status: "completed"}},
			"2026-08-01": {{UserID: 1, Status: "scheduled"}},
		},
	}

	got := report(chat, today)
	current := strings.Index(got, "Отчет за 2026-08")
	previous := strings.Index(got, "Отчет за 2026-07")
	if current < 0 || previous < 0 || current >= previous {
		t.Fatalf("months are missing or in the wrong order: %q", got)
	}
	if strings.Contains(got, "2026-06") {
		t.Fatalf("report contains a month older than the previous one: %q", got)
	}
}

func testReportOmitsMonthsWithoutData(t *testing.T) {
	today := mustDate(t, "2026-01-15")
	chat := &store.Chat{
		Members: map[int64]*store.Member{1: {UserID: 1, Name: "Alice", Active: true}},
		Duties:  map[string][]store.Duty{"2025-12-31": {{UserID: 1, Status: "completed"}}},
	}

	got := report(chat, today)
	if strings.Contains(got, "2026-01") || !strings.Contains(got, "2025-12") {
		t.Fatalf("unexpected report months: %q", got)
	}

	chat.Duties = map[string][]store.Duty{}
	if got := report(chat, today); got != "Нет данных за текущий и прошлый месяц." {
		t.Fatalf("empty report = %q", got)
	}
}

func testDoneAndMissCommandsAreDisabled(t *testing.T) {
	for _, command := range []string{"done", "miss"} {
		if isReadCommand(command) || isWriteCommand(command) {
			t.Fatalf("command %q is still enabled", command)
		}
		if strings.Contains(helpText, "/"+command) {
			t.Fatalf("command %q is still present in help", command)
		}
	}
}

func chatJSON(t *testing.T, chat *store.Chat) string {
	t.Helper()
	data, err := json.Marshal(chat)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func mustDate(t *testing.T, value string) time.Time {
	t.Helper()
	date, err := time.Parse("2006-01-02", value)
	if err != nil {
		t.Fatal(err)
	}
	return date
}
