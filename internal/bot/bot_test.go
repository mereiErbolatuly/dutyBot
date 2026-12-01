package bot

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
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
		testSendMessageRequiresTopic(t)
		testCleaningPlansForSixFiveAndFour(t)
		testCleaningPostponementAndHistory(t)
		testWaterPairRotation(t)
		if databaseURL := os.Getenv("TEST_BOT_DATABASE_URL"); databaseURL != "" {
			testBotNotificationCatchup(t, databaseURL)
		}
	})
}

func testWaterPairRotation(t *testing.T) {
	t.Helper()
	roster := map[int64]*store.Member{
		1: {UserID: 1, Name: "Алия", Username: "aliya"},
		2: {UserID: 2, Name: "Данияр", Username: "daniyar"},
		3: {UserID: 3, Name: "Айжан"},
		4: {UserID: 4, Name: "Арман С"},
	}
	water := store.WaterSchedule{}
	if waterTurn(water, roster) != noWaterPairs {
		t.Fatal("empty queue should offer to add a pair")
	}
	for _, args := range []string{"@ALIYA @daniyar", "Айжан | Арман С"} {
		if message, ok := addWaterPair(&water, roster, args); !ok {
			t.Fatal(message)
		}
	}
	if _, ok := addWaterPair(&water, roster, "@aliya | Айжан"); ok {
		t.Fatal("participant was added to two pairs")
	}
	initial := waterTurn(water, roster)
	if !strings.Contains(initial, "@aliya + @daniyar") || !strings.HasSuffix(initial, "/water_done.") {
		t.Fatalf("unexpected initial assignment: %s", initial)
	}
	if _, ok := finishWaterTurn(&water, roster, 3, ""); ok || waterTurn(water, roster) != initial {
		t.Fatal("someone outside the pair changed the queue")
	}
	if _, ok := finishWaterTurn(&water, roster, 2, "1"); ok || waterTurn(water, roster) != initial {
		t.Fatal("confirmation should use no trip number")
	}
	if message, ok := finishWaterTurn(&water, roster, 2, ""); !ok || !strings.Contains(message, "Айжан + Арман С") {
		t.Fatalf("did not rotate the queue: %s", message)
	}
	if _, ok := finishWaterTurn(&water, roster, 1, ""); ok || water.Pairs[0].ID != 2 {
		t.Fatal("the other member of the previous pair moved the queue again")
	}
	if message, ok := finishWaterTurn(&water, roster, 3, ""); !ok || !strings.Contains(message, "@aliya + @daniyar") {
		t.Fatalf("did not wrap to the first pair: %s", message)
	}
	if message, ok := removeWaterPair(&water, "1"); !ok || water.Pairs[0].ID != 2 {
		t.Fatalf("removing current pair did not advance the queue: %s, %+v", message, water)
	}
	if list := waterPairs(water, roster); !strings.Contains(list, "№2 — Айжан + Арман С (сейчас их очередь)") {
		t.Fatalf("unexpected pair list: %s", list)
	}
}

func testBotNotificationCatchup(t *testing.T, databaseURL string) {
	t.Helper()
	ctx := context.Background()
	repository, err := store.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()
	chatID := -time.Now().UnixNano()
	const topicID = 12
	if err := repository.BindTopic(ctx, chatID, topicID); err != nil {
		t.Fatal(err)
	}
	today := day(time.Now().UTC())
	date := today.Format("2006-01-02")
	if err := repository.Update(ctx, chatID, func(c *store.Chat) error {
		c.Members[1] = &store.Member{UserID: 1, Name: "Alice", Username: "aliya", Active: true, JoinedAt: date}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := repository.SaveCleaning(ctx, chatID, store.CleaningSchedule{Date: date}, nil); err != nil {
		t.Fatal(err)
	}

	oldBot := Bot{store: repository, location: time.UTC, log: slog.Default()}
	oldBot.checkCleanings(ctx, today.Add(8*time.Hour))
	if _, ok, err := repository.ClaimNotification(ctx); err != nil || ok {
		t.Fatalf("notification queued before cleaning reminder time: %v, %v", ok, err)
	}

	messages := make(map[string]int)
	restartedBot := Bot{store: repository, location: time.UTC, log: slog.Default()}
	restartedBot.client = &http.Client{Transport: testTelegramTransport(func(req *http.Request) (*http.Response, error) {
		if err := req.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if req.Form.Get("message_thread_id") != "12" {
			t.Fatalf("wrong topic: %v", req.Form)
		}
		messages[req.Form.Get("text")]++
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"ok":true}`))}, nil
	})}
	for range 2 {
		restartedBot.queueDuties(ctx, today)
		restartedBot.checkCleanings(ctx, today.Add(12*time.Hour))
		for restartedBot.deliverNotification(ctx) {
		}
	}
	duty := "🌅 Новый день! Сегодня дежурит: <b>@aliya</b>"
	cleaning := cleaningText("Сегодня уборка", date, nil, 1)
	if len(messages) != 2 || messages[duty] != 1 || messages[cleaning] != 1 {
		t.Fatalf("missed or duplicate notifications after restart: %v", messages)
	}
}

func testSendMessageRequiresTopic(t *testing.T) {
	t.Helper()
	message := message{Chat: chat{Type: "supergroup"}, ThreadID: 12, IsTopicMessage: true}
	if !message.inForumTopic() {
		t.Fatal("expected forum topic")
	}
	message.IsTopicMessage = false
	if message.inForumTopic() {
		t.Fatal("a reply outside a forum topic must be ignored even if it has a thread ID")
	}
	calls := 0
	b := Bot{log: slog.Default(), client: &http.Client{Transport: testTelegramTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if err := req.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if req.Form.Get("chat_id") != "-123" || req.Form.Get("message_thread_id") != "12" {
			t.Fatalf("wrong destination: %v", req.Form)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"ok":true}`))}, nil
	})}}
	if b.reply(context.Background(), -123, 0, "test") || calls != 0 {
		t.Fatal("must not send without a bound topic")
	}
	if !b.reply(context.Background(), -123, 12, "test") || calls != 1 {
		t.Fatalf("sent %d requests, want 1", calls)
	}
}

type testTelegramTransport func(*http.Request) (*http.Response, error)

func (f testTelegramTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func testCleaningPlansForSixFiveAndFour(t *testing.T) {
	t.Helper()
	c := &store.Chat{Members: make(map[int64]*store.Member)}
	for id := int64(1); id <= 6; id++ {
		c.Members[id] = &store.Member{UserID: id, Name: "Name", Active: true, JoinedAt: "2026-12-01"}
	}
	c.Members[1].Username = "aliya"
	date := "2026-12-09"
	six, count := planCleaning(c, date, 0)
	if count != 6 || len(six) != 6 || six[0].Zone != "түпкі комната" || six[0].UserID != 1 {
		t.Fatalf("six participants: %d, %+v", count, six)
	}
	reminder := cleaningText("Сегодня уборка", date, six, count)
	if !strings.Contains(reminder, `<a href="tg://user?id=1">@aliya</a>`) ||
		!strings.Contains(reminder, `<a href="tg://user?id=2">Name</a>`) {
		t.Fatalf("unexpected mentions in reminder: %q", reminder)
	}
	c.Absences = []store.Absence{{UserID: 1, From: date, To: date}}
	five, count := planCleaning(c, date, 0)
	rotated, _ := planCleaning(c, date, 1)
	if count != 5 || len(five) != 5 || five[0].Zone != "түпкі комната + санузель 2" ||
		five[0].UserID != 2 || rotated[3].Zone != "прихожка + санузель 1" || rotated[0].UserID != 3 {
		t.Fatalf("five participants: %d, %+v / %+v", count, five, rotated)
	}
	c.Members[2].Active = false
	if four, count := planCleaning(c, date, 0); count != 4 || len(four) != 0 {
		t.Fatalf("four participants: %d, %+v", count, four)
	}
}

func testCleaningPostponementAndHistory(t *testing.T) {
	t.Helper()
	date := mustDate(t, "2026-12-09")
	cleaning := store.CleaningSchedule{Date: "2026-12-09", EveQueued: true, DayQueued: true}
	if advanceCleaning(&cleaning, date.AddDate(0, 0, 1)) {
		t.Fatal("understaffed cleaning must wait for manual postponement")
	}
	moveCleaning(&cleaning, date, date.AddDate(0, 0, 1), 2)
	if cleaning.Date != "2026-12-23" || cleaning.EveQueued || cleaning.DayQueued {
		t.Fatalf("postponed schedule: %+v", cleaning)
	}
	cleaning.History = make([]store.CleaningRecord, 5)
	cleaning.Assignments = []store.CleaningAssignment{{UserID: 1, Name: "Alice", Zone: "кухня"}}
	if !advanceCleaning(&cleaning, mustDate(t, "2026-12-24")) || cleaning.Date != "2027-01-06" ||
		cleaning.Round != 1 || len(cleaning.History) != 5 || cleaning.History[0].Date != "2026-12-23" ||
		len(cleaning.History[0].Assignments) != 1 || len(cleaning.Assignments) != 0 {
		t.Fatalf("advanced schedule: %+v", cleaning)
	}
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
