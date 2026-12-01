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
	})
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
	if err := repository.SaveCleaning(ctx, chatID, cleaning); err != nil {
		t.Fatal(err)
	}
	if err := repository.BindTopic(ctx, chatID, 42); err != nil {
		t.Fatal(err)
	}
	settings, err = repository.Settings(ctx, chatID)
	if err != nil || settings.TopicID != 42 || settings.Cleaning.Date != cleaning.Date {
		t.Fatalf("rebind reset cleaning state: %+v, %v", settings, err)
	}
	tuesday, err := repository.CleaningCandidates(ctx, "2099-01-06", cleaning.Date, true)
	if err != nil || !slices.Contains(tuesday, chatID) {
		t.Fatalf("day-before reminder candidate missing: %v, %v", tuesday, err)
	}
	cleaning.EveSent = true
	cleaning.DaySent = true
	cleaning.Assignments = []CleaningAssignment{{UserID: 1, Name: "Alice", Zone: "кухня"}}
	if err := repository.SaveCleaning(ctx, chatID, cleaning); err != nil {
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
