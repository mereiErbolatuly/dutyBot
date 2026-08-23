package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"dutyBot/internal/schedule"
	"dutyBot/internal/store"
)

const helpText = `<b>Бот дежурств</b>

/join Имя — войти в график
/leave — временно выйти из графика
/members — список участников
/today — кто дежурит сегодня
/week — график на 7 дней
/absence ГГГГ-ММ-ДД ГГГГ-ММ-ДД — указать отсутствие
/absences — мои отсутствия
/absence_delete ID — удалить отсутствие
/done [ГГГГ-ММ-ДД] — подтвердить свое дежурство
/miss [ГГГГ-ММ-ДД] — отметить свое дежурство пропущенным
/report [ГГГГ-ММ] — отчет за месяц
/help — эта справка

Будущие дни пересчитываются после каждого изменения. Пропущенное дежурство не засчитывается, поэтому участник автоматически догонит остальных.`

type Bot struct {
	token    string
	store    *store.Store
	client   *http.Client
	log      *slog.Logger
	location *time.Location
}

type update struct {
	UpdateID int64    `json:"update_id"`
	Message  *message `json:"message"`
}
type message struct {
	Chat chat   `json:"chat"`
	From user   `json:"from"`
	Text string `json:"text"`
}
type chat struct {
	ID    int64  `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title"`
}
type user struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}
type apiResponse struct {
	OK          bool            `json:"ok"`
	Description string          `json:"description"`
	Result      json.RawMessage `json:"result"`
}

func New(token string, repository *store.Store, logger *slog.Logger) *Bot {
	location, err := time.LoadLocation(envOr("BOT_TIMEZONE", "Asia/Almaty"))
	if err != nil {
		logger.Warn("invalid BOT_TIMEZONE, using UTC", "error", err)
		location = time.UTC
	}
	return &Bot{token: token, store: repository, client: &http.Client{Timeout: 40 * time.Second}, log: logger, location: location}
}

func (b *Bot) Run(ctx context.Context) error {
	chatIDs, err := b.store.ChatIDs(ctx)
	if err != nil {
		return fmt.Errorf("list chats: %w", err)
	}
	for _, chatID := range chatIDs {
		if err := b.store.Update(ctx, chatID, func(c *store.Chat) error { schedule.Finalize(c, day(time.Now().In(b.location))); return nil }); err != nil {
			return err
		}
	}
	go b.dailyLoop(ctx)
	var offset int64
	for ctx.Err() == nil {
		updates, err := b.getUpdates(ctx, offset)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			b.log.Error("get updates", "error", err)
			time.Sleep(2 * time.Second)
			continue
		}
		for _, item := range updates {
			offset = item.UpdateID + 1
			if item.Message != nil && strings.HasPrefix(item.Message.Text, "/") {
				b.handle(ctx, item.Message)
			}
		}
	}
	return ctx.Err()
}

func (b *Bot) handle(ctx context.Context, m *message) {
	command, args := parseCommand(m.Text)
	if command == "start" || command == "help" {
		b.reply(ctx, m.Chat.ID, helpText)
		return
	}
	if m.Chat.Type == "private" {
		b.reply(ctx, m.Chat.ID, "Добавьте меня в групповой чат и используйте команды там.")
		return
	}

	var response string
	err := b.store.Update(ctx, m.Chat.ID, func(c *store.Chat) error {
		c.Title = m.Chat.Title
		today := day(time.Now().In(b.location))
		schedule.Finalize(c, today)
		switch command {
		case "join":
			response = join(c, m.From, args, today)
		case "leave":
			response = leave(c, m.From.ID)
		case "members":
			response = members(c)
		case "today":
			response = todayText(c, today)
		case "week":
			response = weekText(c, today)
		case "absence":
			response = addAbsence(c, m.From.ID, args, today)
		case "absences":
			response = absences(c, m.From.ID)
		case "absence_delete":
			response = deleteAbsence(c, m.From.ID, args)
		case "done":
			response = setDutyStatus(c, m.From.ID, args, today, "completed")
		case "miss":
			response = setDutyStatus(c, m.From.ID, args, today, "missed")
		case "report":
			response = report(c, args, today)
		default:
			response = "Не знаю эту команду. Нажмите /help."
		}
		// A newly joined first member must receive today's still-empty slot.
		schedule.Finalize(c, today)
		return nil
	})
	if err != nil {
		b.log.Error("handle command", "error", err)
		response = "Не удалось сохранить изменения. Попробуйте еще раз."
	}
	b.reply(ctx, m.Chat.ID, response)
}

func join(c *store.Chat, u user, args string, today time.Time) string {
	name := strings.TrimSpace(args)
	if name == "" {
		name = strings.TrimSpace(u.FirstName + " " + u.LastName)
	}
	if existing := c.Members[u.ID]; existing != nil {
		existing.Name, existing.Username, existing.Active = name, u.Username, true
		return "✅ " + mention(existing) + " участвует в графике."
	}
	active := 0
	for _, member := range c.Members {
		if member.Active {
			active++
		}
	}
	if active >= 6 {
		return "В графике уже 6 человек. Сначала один из участников должен выполнить /leave."
	}
	c.Members[u.ID] = &store.Member{UserID: u.ID, Name: name, Username: u.Username, Active: true, JoinedAt: today.Format(schedule.DateLayout)}
	return "✅ " + mention(c.Members[u.ID]) + " добавлен(а) в график."
}

func leave(c *store.Chat, userID int64) string {
	member := c.Members[userID]
	if member == nil || !member.Active {
		return "Вы не участвуете в графике."
	}
	member.Active = false
	return "Вы исключены из будущего графика. Вернуться можно командой /join."
}

func members(c *store.Chat) string {
	list := make([]*store.Member, 0, len(c.Members))
	for _, member := range c.Members {
		if member.Active {
			list = append(list, member)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	if len(list) == 0 {
		return "В графике пока никого нет. Каждый участник должен выполнить /join Имя."
	}
	var out strings.Builder
	out.WriteString("<b>Участники (" + strconv.Itoa(len(list)) + "/6)</b>\n")
	for _, member := range list {
		out.WriteString("• " + mention(member) + "\n")
	}
	return strings.TrimSpace(out.String())
}

func todayText(c *store.Chat, today time.Time) string {
	member := schedule.Finalize(c, today)
	if member == nil {
		return "Сегодня дежурного нет: все отсутствуют или список участников пуст."
	}
	return "🧹 Сегодня дежурит: <b>" + mention(member) + "</b>"
}

func weekText(c *store.Chat, today time.Time) string {
	days := schedule.Preview(c, today, 7)
	var out strings.Builder
	out.WriteString("<b>График на 7 дней</b>\n")
	for _, item := range days {
		name := "— никто не доступен"
		if item.Member != nil {
			name = mention(item.Member)
		}
		out.WriteString(fmt.Sprintf("%s, %s — %s\n", weekday(item.Date), item.Date.Format("02.01"), name))
	}
	return strings.TrimSpace(out.String())
}

func addAbsence(c *store.Chat, userID int64, args string, today time.Time) string {
	if c.Members[userID] == nil {
		return "Сначала добавьтесь в график: /join Имя"
	}
	parts := strings.Fields(args)
	if len(parts) != 2 {
		return "Формат: /absence ГГГГ-ММ-ДД ГГГГ-ММ-ДД"
	}
	from, err1 := time.ParseInLocation(schedule.DateLayout, parts[0], today.Location())
	to, err2 := time.ParseInLocation(schedule.DateLayout, parts[1], today.Location())
	if err1 != nil || err2 != nil || to.Before(from) {
		return "Проверьте даты. Пример: /absence 2026-09-01 2026-09-05"
	}
	if to.Before(today) {
		return "Нельзя добавить отсутствие, которое уже закончилось."
	}
	id := c.NextAbsID
	c.NextAbsID++
	c.Absences = append(c.Absences, store.Absence{ID: id, UserID: userID, From: parts[0], To: parts[1]})
	if !today.Before(from) && !today.After(to) {
		cancelToday(c, userID, today)
		schedule.Finalize(c, today)
	}
	return fmt.Sprintf("✅ Отсутствие №%d учтено: %s–%s. Будущий график пересчитан.", id, from.Format("02.01.2006"), to.Format("02.01.2006"))
}

func absences(c *store.Chat, userID int64) string {
	var out strings.Builder
	out.WriteString("<b>Ваши отсутствия</b>\n")
	count := 0
	for _, a := range c.Absences {
		if a.UserID == userID {
			count++
			out.WriteString(fmt.Sprintf("№%d: %s — %s\n", a.ID, a.From, a.To))
		}
	}
	if count == 0 {
		return "У вас нет указанных отсутствий."
	}
	return strings.TrimSpace(out.String())
}

func deleteAbsence(c *store.Chat, userID int64, args string) string {
	id, err := strconv.ParseInt(strings.TrimSpace(args), 10, 64)
	if err != nil {
		return "Формат: /absence_delete ID"
	}
	for i, a := range c.Absences {
		if a.ID == id && a.UserID == userID {
			c.Absences = append(c.Absences[:i], c.Absences[i+1:]...)
			return "✅ Отсутствие удалено. Будущий график пересчитан."
		}
	}
	return "Отсутствие с таким ID не найдено."
}

func setDutyStatus(c *store.Chat, userID int64, args string, today time.Time, status string) string {
	date := today
	if strings.TrimSpace(args) != "" {
		parsed, err := time.ParseInLocation(schedule.DateLayout, strings.TrimSpace(args), today.Location())
		if err != nil || parsed.After(today) {
			return "Укажите сегодняшнюю или прошедшую дату: ГГГГ-ММ-ДД"
		}
		date = parsed
	}
	key := date.Format(schedule.DateLayout)
	for i := len(c.Duties[key]) - 1; i >= 0; i-- {
		if c.Duties[key][i].UserID == userID && c.Duties[key][i].Status != "cancelled" {
			c.Duties[key][i].Status = status
			if status == "missed" && key == today.Format(schedule.DateLayout) {
				schedule.Finalize(c, today)
			}
			if status == "completed" {
				return "✅ Дежурство отмечено выполненным."
			}
			return "⚠️ Дежурство отмечено пропущенным. Оно не засчитано, график скорректирован."
		}
	}
	return "На эту дату вы не были назначены дежурным."
}

func report(c *store.Chat, args string, today time.Time) string {
	month := strings.TrimSpace(args)
	if month == "" {
		month = today.Format("2006-01")
	}
	if _, err := time.Parse("2006-01", month); err != nil {
		return "Формат: /report ГГГГ-ММ"
	}
	type row struct {
		member       *store.Member
		done, missed []string
	}
	rows := make(map[int64]*row)
	for id, member := range c.Members {
		rows[id] = &row{member: member}
	}
	for date, duties := range c.Duties {
		if !strings.HasPrefix(date, month+"-") {
			continue
		}
		for _, duty := range duties {
			r := rows[duty.UserID]
			if r == nil || duty.Status == "cancelled" {
				continue
			}
			short := date[8:10]
			if duty.Status == "missed" {
				r.missed = append(r.missed, short)
			} else {
				r.done = append(r.done, short)
			}
		}
	}
	list := make([]*row, 0, len(rows))
	for _, r := range rows {
		list = append(list, r)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].member.Name < list[j].member.Name })
	var out strings.Builder
	out.WriteString("<b>Отчет за " + html.EscapeString(month) + "</b>\n")
	for _, r := range list {
		sort.Strings(r.done)
		sort.Strings(r.missed)
		out.WriteString(fmt.Sprintf("• %s — %d", mention(r.member), len(r.done)))
		if len(r.done) > 0 {
			out.WriteString(" (" + strings.Join(r.done, ", ") + ")")
		}
		if len(r.missed) > 0 {
			out.WriteString("; пропущено: " + strings.Join(r.missed, ", "))
		}
		out.WriteByte('\n')
	}
	return strings.TrimSpace(out.String())
}

func cancelToday(c *store.Chat, userID int64, today time.Time) {
	key := today.Format(schedule.DateLayout)
	for i := range c.Duties[key] {
		if c.Duties[key][i].UserID == userID && c.Duties[key][i].Status == "scheduled" {
			c.Duties[key][i].Status = "cancelled"
		}
	}
}

func (b *Bot) dailyLoop(ctx context.Context) {
	lastDate := time.Now().In(b.location).Format(schedule.DateLayout)
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			now = now.In(b.location)
			current := now.Format(schedule.DateLayout)
			if current == lastDate {
				continue
			}
			lastDate = current
			chatIDs, err := b.store.ChatIDs(ctx)
			if err != nil {
				b.log.Error("list chats for daily assignment", "error", err)
				continue
			}
			for _, chatID := range chatIDs {
				var member *store.Member
				err := b.store.Update(ctx, chatID, func(c *store.Chat) error { member = schedule.Finalize(c, day(now)); return nil })
				if err != nil {
					b.log.Error("daily assignment", "error", err)
					continue
				}
				if member != nil {
					b.reply(ctx, chatID, "🌅 Новый день! Сегодня дежурит: <b>"+mention(member)+"</b>")
				}
			}
		}
	}
}

func (b *Bot) getUpdates(ctx context.Context, offset int64) ([]update, error) {
	form := url.Values{"offset": {strconv.FormatInt(offset, 10)}, "timeout": {"30"}, "allowed_updates": {`["message"]`}}
	var result []update
	if err := b.call(ctx, "getUpdates", form, &result); err != nil {
		return nil, err
	}
	return result, nil
}

func (b *Bot) reply(ctx context.Context, chatID int64, text string) {
	form := url.Values{"chat_id": {strconv.FormatInt(chatID, 10)}, "text": {text}, "parse_mode": {"HTML"}, "disable_web_page_preview": {"true"}}
	if err := b.call(ctx, "sendMessage", form, nil); err != nil {
		b.log.Error("send message", "error", err)
	}
}

func (b *Bot) call(ctx context.Context, method string, form url.Values, target any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.telegram.org/bot"+b.token+"/"+method, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := b.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var envelope apiResponse
	if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		return err
	}
	if !envelope.OK {
		return fmt.Errorf("telegram %s: %s", method, envelope.Description)
	}
	if target != nil {
		return json.Unmarshal(envelope.Result, target)
	}
	return nil
}

func parseCommand(text string) (string, string) {
	parts := strings.SplitN(strings.TrimSpace(text), " ", 2)
	command := strings.TrimPrefix(strings.ToLower(parts[0]), "/")
	if at := strings.IndexByte(command, '@'); at >= 0 {
		command = command[:at]
	}
	if len(parts) == 1 {
		return command, ""
	}
	return command, strings.TrimSpace(parts[1])
}
func mention(m *store.Member) string {
	if m.Username != "" {
		return "@" + html.EscapeString(m.Username)
	}
	return html.EscapeString(m.Name)
}
func day(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}
func weekday(t time.Time) string {
	return [...]string{"Вс", "Пн", "Вт", "Ср", "Чт", "Пт", "Сб"}[t.Weekday()]
}
func envOr(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}
