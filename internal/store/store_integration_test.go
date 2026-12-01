package store

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"
)

func FuzzPostgresIntegration(f *testing.F) {
	if os.Getenv("TEST_DATABASE_URL") == "" {
		f.Skip("TEST_DATABASE_URL is not set")
	}
	f.Add(uint8(0))
	f.Fuzz(func(t *testing.T, _ uint8) {
		testPostgresRoundTrip(t)
		testPostgresGetDoesNotCreateChat(t)
		testPostgresChatSettings(t)
		testNotificationOutbox(t)
	})
}

func testNotificationOutbox(t *testing.T) {
	ctx := context.Background()
	repository, err := Open(ctx, os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()

	chatID := -time.Now().UnixNano()
	defer repository.pool.Exec(ctx, `DELETE FROM chats WHERE chat_id = $1`, chatID)
	if err := repository.BindTopic(ctx, chatID, 21); err != nil {
		t.Fatal(err)
	}
	date := time.Now().UTC().Format("2006-01-02")
	notice := Notification{Kind: DutyNotice, Date: date, Text: "Duty", ExpiresAt: time.Now().Add(time.Hour)}
	for range 2 {
		err := repository.UpdateWithNotification(ctx, chatID, func(c *Chat) (*Notification, error) {
			c.Members[1] = &Member{UserID: 1, Name: "Alice", Active: true, JoinedAt: date}
			return &notice, nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	candidates, err := repository.DutyCandidates(ctx, date)
	if err != nil || slices.Contains(candidates, chatID) {
		t.Fatalf("daily duty was already queued: %v, %v", candidates, err)
	}
	first, ok, err := repository.ClaimNotification(ctx)
	if err != nil || !ok || first.ChatID != chatID || first.TopicID != 21 || first.Text != "Duty" {
		t.Fatalf("initial claim: %+v, %v, %v", first, ok, err)
	}
	if _, ok, err := repository.ClaimNotification(ctx); err != nil || ok {
		t.Fatalf("claim before retry is due: %v, %v", ok, err)
	}
	if err := repository.BindTopic(ctx, chatID, 42); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.pool.Exec(ctx, `UPDATE notifications SET retry_at = now() WHERE notification_id = $1`, first.ID); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	retry, ok, err := reopened.ClaimNotification(ctx)
	if err != nil || !ok || retry.ID != first.ID || retry.TopicID != 42 {
		t.Fatalf("retry after reconnect and rebind: %+v, %v, %v", retry, ok, err)
	}
	if err := reopened.MarkNotificationSent(ctx, retry.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := reopened.ClaimNotification(ctx); err != nil || ok {
		t.Fatalf("confirmed notification was retried: %v, %v", ok, err)
	}

	cleaning := CleaningSchedule{Date: date, DayQueued: true}
	expired := Notification{Kind: CleaningEveNotice, Date: date, Text: "Old eve", ExpiresAt: time.Now().Add(-time.Hour)}
	if err := reopened.SaveCleaning(ctx, chatID, cleaning, &expired); err != nil {
		t.Fatal(err)
	}
	day := Notification{Kind: CleaningDayNotice, Date: date, Text: "Old plan", ExpiresAt: notice.ExpiresAt}
	if err := reopened.SaveCleaning(ctx, chatID, cleaning, &day); err != nil {
		t.Fatal(err)
	}
	day.Text = "New plan"
	if err := reopened.SaveCleaning(ctx, chatID, cleaning, &day); err != nil {
		t.Fatal(err)
	}
	latest, ok, err := reopened.ClaimNotification(ctx)
	if err != nil || !ok || latest.Text != "New plan" {
		t.Fatalf("latest unexpired cleaning plan: %+v, %v, %v", latest, ok, err)
	}
	cleaning = CleaningSchedule{Date: time.Now().UTC().AddDate(0, 0, 7).Format("2006-01-02")}
	if err := reopened.SaveCleaning(ctx, chatID, cleaning, nil); err != nil {
		t.Fatal(err)
	}
	pending := 0
	if err := reopened.pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE chat_id = $1 AND sent_at IS NULL`, chatID).Scan(&pending); err != nil || pending != 0 {
		t.Fatalf("postponed cleaning left pending notices: %d, %v", pending, err)
	}
}

func testPostgresChatSettings(t *testing.T) {
	ctx := context.Background()
	repository, err := Open(ctx, os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()
	chatID := -time.Now().UnixNano()
	defer repository.pool.Exec(ctx, `DELETE FROM chats WHERE chat_id = $1`, chatID)

	settings, err := repository.Settings(ctx, chatID)
	if err != nil || settings.TopicID != 0 {
		t.Fatalf("unbound topic: %+v, %v", settings, err)
	}
	if err := repository.BindTopic(ctx, chatID, 21); err != nil {
		t.Fatal(err)
	}
	cleaning := CleaningSchedule{Date: "2099-01-07"}
	if err := repository.SaveCleaning(ctx, chatID, cleaning, nil); err != nil {
		t.Fatal(err)
	}
	if err := repository.UpdateWater(ctx, chatID, func(water *WaterSchedule) bool {
		water.Pairs = []WaterPair{{ID: 1, UserIDs: [2]int64{10, 20}}}
		water.NextPairID = 2
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if err := repository.BindTopic(ctx, chatID, 42); err != nil {
		t.Fatal(err)
	}
	settings, err = repository.Settings(ctx, chatID)
	if err != nil || settings.TopicID != 42 || settings.Cleaning.Date != cleaning.Date {
		t.Fatalf("rebind reset cleaning state: %+v, %v", settings, err)
	}
	if err := repository.UpdateWater(ctx, chatID, func(water *WaterSchedule) bool {
		water.NextPairID++
		return false
	}); err != nil {
		t.Fatal(err)
	}
	settings, err = repository.Settings(ctx, chatID)
	if err != nil || settings.Water.NextPairID != 2 || len(settings.Water.Pairs) != 1 ||
		settings.Water.Pairs[0].UserIDs != [2]int64{10, 20} {
		t.Fatalf("water state did not survive rebind or a rejected edit: %+v, %v", settings, err)
	}
	tuesday, err := repository.CleaningCandidates(ctx, "2099-01-06", cleaning.Date, true)
	if err != nil || !slices.Contains(tuesday, chatID) {
		t.Fatalf("day-before reminder candidate missing: %v, %v", tuesday, err)
	}
	cleaning.EveQueued = true
	cleaning.DayQueued = true
	cleaning.Assignments = []CleaningAssignment{{UserID: 1, Name: "Alice", Zone: "кухня"}}
	if err := repository.SaveCleaning(ctx, chatID, cleaning, nil); err != nil {
		t.Fatal(err)
	}
	wednesday, err := repository.CleaningCandidates(ctx, cleaning.Date, "2099-01-08", true)
	if err != nil || slices.Contains(wednesday, chatID) {
		t.Fatalf("already sent reminder returned: %v, %v", wednesday, err)
	}
	thursday, err := repository.CleaningCandidates(ctx, "2099-01-08", "2099-01-09", false)
	if err != nil || !slices.Contains(thursday, chatID) {
		t.Fatalf("history rollover candidate missing: %v, %v", thursday, err)
	}
}

func testPostgresRoundTrip(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	repository, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()

	const chatID int64 = -900000000001
	err = repository.Update(ctx, chatID, func(chat *Chat) error {
		chat.Title = "integration-test"
		chat.NextAbsID = 2
		chat.Members[10] = &Member{UserID: 10, Name: "Alice", Active: true, JoinedAt: "2026-08-23"}
		chat.Absences = []Absence{{ID: 1, UserID: 10, From: "2026-08-24", To: "2026-08-25"}}
		chat.Duties["2026-08-23"] = []Duty{{UserID: 10, Status: "completed"}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	chat, err := repository.Get(ctx, chatID)
	if err != nil {
		t.Fatal(err)
	}
	if chat.Title != "integration-test" || chat.NextAbsID != 2 {
		t.Fatalf("chat metadata was not persisted: %#v", chat)
	}
	if got := chat.Members[10]; got == nil || got.Name != "Alice" || !got.Active {
		t.Fatalf("member was not persisted: %#v", got)
	}
	if len(chat.Absences) != 1 || chat.Absences[0].To != "2026-08-25" {
		t.Fatalf("absence was not persisted: %#v", chat.Absences)
	}
	if got := chat.Duties["2026-08-23"]; len(got) != 1 || got[0].Status != "completed" {
		t.Fatalf("duty was not persisted: %#v", got)
	}

	chat.Title = "must-not-be-saved"
	stored, err := repository.Get(ctx, chatID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Title != "integration-test" {
		t.Fatalf("Get persisted an in-memory change: title = %q", stored.Title)
	}
}

func testPostgresGetDoesNotCreateChat(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	repository, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()

	chatID := -time.Now().UnixNano()
	chat, err := repository.Get(ctx, chatID)
	if err != nil {
		t.Fatal(err)
	}
	if len(chat.Members) != 0 || len(chat.Absences) != 0 || len(chat.Duties) != 0 {
		t.Fatalf("new chat is not empty: %#v", chat)
	}

	var count int
	if err := repository.pool.QueryRow(ctx, `SELECT count(*) FROM chats WHERE chat_id = $1`, chatID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("Get created chat %d in the database", chatID)
	}
}
