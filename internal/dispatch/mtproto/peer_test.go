package mtproto

import (
	"testing"

	"github.com/gotd/td/tg"
)

func TestInputPeerFromRegisteredBotAPIChat(t *testing.T) {
	tests := []struct {
		name, id, kind string
		want           tg.InputPeerClass
	}{
		{"private", "123456789", "private", &tg.InputPeerUser{UserID: 123456789}},
		{"basic group with channel-like prefix", "-100123", "group", &tg.InputPeerChat{ChatID: 100123}},
		{"supergroup", "-100987654321", "supergroup", &tg.InputPeerChannel{ChannelID: 987654321}},
		{"channel", "-10042", "channel", &tg.InputPeerChannel{ChannelID: 42}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := inputPeer(tt.id, tt.kind)
			if err != nil {
				t.Fatal(err)
			}
			switch expected := tt.want.(type) {
			case *tg.InputPeerUser:
				p, ok := got.(*tg.InputPeerUser)
				if !ok || p.UserID != expected.UserID || p.AccessHash != 0 {
					t.Fatalf("wrong user peer: %#v", got)
				}
			case *tg.InputPeerChat:
				p, ok := got.(*tg.InputPeerChat)
				if !ok || p.ChatID != expected.ChatID {
					t.Fatalf("wrong basic group peer: %#v", got)
				}
			case *tg.InputPeerChannel:
				p, ok := got.(*tg.InputPeerChannel)
				if !ok || p.ChannelID != expected.ChannelID || p.AccessHash != 0 {
					t.Fatalf("wrong channel peer: %#v", got)
				}
			}
		})
	}
}

func TestInputPeerRejectsMalformedOrMismatchedChat(t *testing.T) {
	for _, tt := range []struct{ id, kind string }{
		{"", "private"}, {"0", "private"}, {"-5", "private"},
		{"5", "group"}, {"-9223372036854775808", "group"},
		{"-1234", "channel"}, {"-100", "channel"}, {"-1000", "channel"}, {"-100xyz", "supergroup"},
		{"5", "unknown"},
	} {
		if peer, err := inputPeer(tt.id, tt.kind); err == nil || peer != nil {
			t.Fatalf("accepted %q %q as %#v", tt.id, tt.kind, peer)
		}
	}
}
