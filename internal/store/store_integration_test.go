package store

import (
	"context"
	"os"
	"testing"
)

func TestPostgresRoundTrip(t *testing.T) {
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

	err = repository.Update(ctx, chatID, func(chat *Chat) error {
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
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
