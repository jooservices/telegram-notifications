package main

import "github.com/gotd/td/tg"

// messageIDFromUpdates accepts only a mapping for this persisted random ID.
// A short sent response is scoped to the request that returned it.
func messageIDFromUpdates(result tg.UpdatesClass, randomID int64) (int, bool) {
	switch updates := result.(type) {
	case *tg.Updates:
		return matchingUpdateMessageID(updates.Updates, randomID)
	case *tg.UpdatesCombined:
		return matchingUpdateMessageID(updates.Updates, randomID)
	case *tg.UpdateShort:
		return matchingUpdateMessageID([]tg.UpdateClass{updates.Update}, randomID)
	case *tg.UpdateShortSentMessage:
		return updates.ID, updates.ID > 0
	default:
		return 0, false
	}
}

func matchingUpdateMessageID(updates []tg.UpdateClass, randomID int64) (int, bool) {
	for _, update := range updates {
		mapping, ok := update.(*tg.UpdateMessageID)
		if ok && mapping.RandomID == randomID && mapping.ID > 0 {
			return mapping.ID, true
		}
	}
	return 0, false
}
