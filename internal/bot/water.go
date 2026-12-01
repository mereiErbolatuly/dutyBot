package bot

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"dutyBot/internal/store"
)

const noWaterPairs = "Пар для воды пока нет. Добавьте первую через /water_add @ник1 @ник2."

func (b *Bot) handleWater(ctx context.Context, chatID, userID int64, water store.WaterSchedule, command, args string) (string, bool) {
	switch command {
	case "water", "water_pairs", "water_add", "water_remove", "water_done":
	default:
		return "", false
	}

	c, err := b.store.Get(ctx, chatID)
	if err != nil {
		b.log.Error("load members for water schedule", "error", err)
		return "Не удалось получить данные. Попробуйте еще раз.", true
	}
	switch command {
	case "water":
		return waterTurn(water, c.Members), true
	case "water_pairs":
		return waterPairs(water, c.Members), true
	}

	response := ""
	err = b.store.UpdateWater(ctx, chatID, func(current *store.WaterSchedule) bool {
		changed := false
		switch command {
		case "water_add":
			response, changed = addWaterPair(current, c.Members, args)
		case "water_remove":
			response, changed = removeWaterPair(current, args)
		case "water_done":
			response, changed = finishWaterTurn(current, c.Members, userID, args)
		}
		return changed
	})
	if err != nil {
		b.log.Error("save water schedule", "error", err)
		return "Не удалось сохранить изменения. Попробуйте еще раз.", true
	}
	return response, true
}

func addWaterPair(water *store.WaterSchedule, members map[int64]*store.Member, args string) (string, bool) {
	first, second, separated := strings.Cut(args, "|")
	if !separated {
		parts := strings.Fields(args)
		if len(parts) != 2 {
			return "Формат: /water_add @ник1 @ник2 или /water_add Имя 1 | Имя 2", false
		}
		first, second = parts[0], parts[1]
	}
	a := findWaterMember(members, strings.TrimSpace(first))
	b := findWaterMember(members, strings.TrimSpace(second))
	if a == nil || b == nil {
		return "Не удалось однозначно найти обоих участников. Используйте их @ники или имена из /join.", false
	}
	if a.UserID == b.UserID {
		return "В паре должны быть два разных человека.", false
	}
	for _, pair := range water.Pairs {
		if slices.Contains(pair.UserIDs[:], a.UserID) || slices.Contains(pair.UserIDs[:], b.UserID) {
			return "Один из участников уже в паре. Посмотрите /water_pairs.", false
		}
	}
	pair := store.WaterPair{ID: max(water.NextPairID, 1), UserIDs: [2]int64{a.UserID, b.UserID}}
	water.NextPairID = pair.ID + 1
	water.Pairs = append(water.Pairs, pair)
	return fmt.Sprintf("✅ Пара №%d добавлена: %s", pair.ID, waterPairNames(pair, members)), true
}

func findWaterMember(members map[int64]*store.Member, label string) *store.Member {
	if label == "" {
		return nil
	}
	username, byUsername := strings.CutPrefix(label, "@")
	match := (*store.Member)(nil)
	for _, member := range members {
		if byUsername {
			if member.Username == "" || !strings.EqualFold(member.Username, username) {
				continue
			}
		} else if !strings.EqualFold(member.Name, label) {
			continue
		}
		if match != nil {
			return nil
		}
		match = member
	}
	return match
}

func removeWaterPair(water *store.WaterSchedule, args string) (string, bool) {
	id, err := strconv.ParseInt(args, 10, 64)
	if err != nil || id < 1 {
		return "Укажите номер пары из /water_pairs. Пример: /water_remove 2", false
	}
	for index, pair := range water.Pairs {
		if pair.ID != id {
			continue
		}
		water.Pairs = slices.Delete(water.Pairs, index, index+1)
		return fmt.Sprintf("✅ Пара №%d удалена. /water_pairs", id), true
	}
	return "Пара с таким номером не найдена. /water_pairs", false
}

func finishWaterTurn(water *store.WaterSchedule, members map[int64]*store.Member, userID int64, args string) (string, bool) {
	if args != "" {
		return "Формат: /water_done", false
	}
	if len(water.Pairs) == 0 {
		return noWaterPairs, false
	}
	pair := water.Pairs[0]
	if !slices.Contains(pair.UserIDs[:], userID) {
		return "Подтвердить поход может только участник текущей пары.", false
	}
	copy(water.Pairs, water.Pairs[1:])
	water.Pairs[len(water.Pairs)-1] = pair
	return "✅ Поход за водой подтверждён. Следующая пара: " + waterPairNames(water.Pairs[0], members), true
}

func waterTurn(water store.WaterSchedule, members map[int64]*store.Member) string {
	if len(water.Pairs) == 0 {
		return noWaterPairs
	}
	return "💧 <b>За водой идут:</b> " + waterPairNames(water.Pairs[0], members) +
		"\nПосле похода один из пары отправляет /water_done."
}

func waterPairs(water store.WaterSchedule, members map[int64]*store.Member) string {
	if len(water.Pairs) == 0 {
		return noWaterPairs
	}
	out := strings.Builder{}
	out.WriteString("💧 <b>Пары по воде</b>")
	for index, pair := range water.Pairs {
		fmt.Fprintf(&out, "\n• №%d — %s", pair.ID, waterPairNames(pair, members))
		if index == 0 {
			out.WriteString(" (сейчас их очередь)")
		}
	}
	return out.String()
}

func waterPairNames(pair store.WaterPair, members map[int64]*store.Member) string {
	labels := [2]string{}
	for i, id := range pair.UserIDs {
		if member := members[id]; member != nil {
			labels[i] = mention(member)
		} else {
			labels[i] = strconv.FormatInt(id, 10)
		}
	}
	return labels[0] + " + " + labels[1]
}
