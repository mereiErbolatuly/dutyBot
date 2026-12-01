package bot

import (
	"context"
	"time"

	"dutyBot/internal/schedule"
	"dutyBot/internal/store"
)

func (b *Bot) dailyLoop(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	for ctx.Err() == nil {
		now := time.Now().In(b.location)
		b.queueDuties(ctx, day(now))
		b.checkCleanings(ctx, now)
		for b.deliverNotification(ctx) {
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (b *Bot) queueDuties(ctx context.Context, today time.Time) {
	date := today.Format(schedule.DateLayout)
	chatIDs, err := b.store.DutyCandidates(ctx, date)
	if err != nil {
		b.log.Error("list due duties", "error", err)
		return
	}
	for _, chatID := range chatIDs {
		b.mu.Lock()
		err := b.store.UpdateWithNotification(ctx, chatID, func(c *store.Chat) (*store.Notification, error) {
			member := schedule.Finalize(c, today)
			return &store.Notification{
				Kind:      store.DutyNotice,
				Date:      date,
				Text:      dutyNoticeText(member),
				ExpiresAt: today.AddDate(0, 0, 1),
			}, nil
		})
		b.mu.Unlock()
		if err != nil {
			b.log.Error("queue daily duty", "chat_id", chatID, "error", err)
		}
	}
}

func dutyNoticeText(member *store.Member) string {
	if member == nil {
		return "Сегодня дежурного нет: все отсутствуют или список участников пуст."
	}
	return "🌅 Новый день! Сегодня дежурит: <b>" + mention(member) + "</b>"
}

func (b *Bot) deliverNotification(ctx context.Context) bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	notice, ok, err := b.store.ClaimNotification(ctx)
	if err != nil {
		b.log.Error("claim notification", "error", err)
		return false
	}
	if !ok {
		return false
	}
	text := notice.Text
	if notice.Kind == store.DutyNotice {
		c, err := b.store.Get(ctx, notice.ChatID)
		if err != nil {
			b.log.Error("refresh duty before delivery", "error", err)
			return true
		}
		text = dutyNoticeText(schedule.Preview(c, day(time.Now().In(b.location)), 1)[0].Member)
	}
	if !time.Now().Before(notice.ExpiresAt) {
		return true
	}
	sendCtx, cancel := context.WithDeadline(ctx, notice.ExpiresAt)
	defer cancel()
	if b.reply(sendCtx, notice.ChatID, notice.TopicID, text) {
		if err := b.store.MarkNotificationSent(ctx, notice.ID); err != nil {
			b.log.Error("acknowledge notification", "notification_id", notice.ID, "error", err)
		}
	}
	return true
}
