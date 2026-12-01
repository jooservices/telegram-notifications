package mtproto

import (
	"errors"
	"strconv"
	"strings"

	"github.com/gotd/td/tg"
)

// inputPeer converts a canonical Bot API chat ID into the peer expected by
// MTProto. Telegram permits bots to use a zero access hash when no hash is
// available for a peer they can already address. The chat type must come from
// registration: a basic group ID can also start with -100.
func inputPeer(chatID, chatType string) (tg.InputPeerClass, error) {
	id, err := strconv.ParseInt(chatID, 10, 64)
	if err != nil || id == 0 {
		return nil, errors.New("invalid registered Telegram chat ID")
	}
	switch chatType {
	case "private":
		if id < 1 {
			return nil, errors.New("invalid private Telegram chat ID")
		}
		return &tg.InputPeerUser{UserID: id, AccessHash: 0}, nil
	case "group":
		if id >= 0 || id == -1<<63 {
			return nil, errors.New("invalid group Telegram chat ID")
		}
		return &tg.InputPeerChat{ChatID: -id}, nil
	case "supergroup", "channel":
		if !strings.HasPrefix(chatID, "-100") || len(chatID) <= 4 {
			return nil, errors.New("invalid channel Telegram chat ID")
		}
		channelID, err := strconv.ParseInt(chatID[4:], 10, 64)
		if err != nil || channelID <= 0 {
			return nil, errors.New("invalid channel Telegram chat ID")
		}
		return &tg.InputPeerChannel{ChannelID: channelID, AccessHash: 0}, nil
	default:
		return nil, errors.New("unknown registered Telegram chat type")
	}
}
