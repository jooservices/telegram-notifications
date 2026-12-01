// Package mtproto sends notifications with Telegram's server-side random_id
// deduplication. The random ID is persisted by the outbox before any dispatch.
package mtproto

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/gotd/td/telegram/bot"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"github.com/jooservices/telegram-notifications/internal/dispatch"
	"github.com/jooservices/telegram-notifications/internal/registry"
)

const sendTimeout = 20 * time.Second // Must remain below the worker's 30s lease.

type Client struct {
	appID       int
	appHash     string
	sessionRoot string
	box         *registry.AESBox
	start       func(context.Context, int, string, string, string) (session, error)
}

type session interface {
	SendMessage(context.Context, *tg.MessagesSendMessageRequest) (tg.UpdatesClass, error)
	Close() error
}

type gotdSession struct {
	send  func(context.Context, *tg.MessagesSendMessageRequest) (tg.UpdatesClass, error)
	close func() error
}

func (s gotdSession) SendMessage(ctx context.Context, request *tg.MessagesSendMessageRequest) (tg.UpdatesClass, error) {
	return s.send(ctx, request)
}

func (s gotdSession) Close() error { return s.close() }

var gotdStart = bot.Start
var currentEUID = os.Geteuid

func startSession(ctx context.Context, appID int, appHash, token, dir string) (session, error) {
	client, err := gotdStart(ctx, appID, appHash, token, bot.Options{Dir: dir, MaxLoginWait: -1})
	if err != nil {
		return nil, err
	}
	return gotdSession{send: client.API().MessagesSendMessage, close: client.Close}, nil
}

var _ dispatch.Gateway = (*Client)(nil)

func New(appID int, appHash, sessionRoot string, box *registry.AESBox) (*Client, error) {
	if appID <= 0 || appHash == "" || !filepath.IsAbs(sessionRoot) || box == nil {
		return nil, errors.New("invalid MTProto worker configuration")
	}
	return &Client{appID: appID, appHash: appHash, sessionRoot: sessionRoot, box: box, start: startSession}, nil
}

func (c *Client) Send(ctx context.Context, claim dispatch.Claim) (int64, error) {
	if claim.RandomID == 0 || claim.BotID == "" || claim.Text == "" {
		return 0, dispatch.ErrDefiniteFailure
	}
	peer, err := inputPeer(claim.ChatID, claim.ChatType)
	if err != nil {
		return 0, dispatch.ErrDefiniteFailure
	}
	token, err := c.box.Open(claim.BotSecret)
	if err != nil {
		return 0, dispatch.ErrDefiniteFailure
	}
	if !safeBotID(claim.BotID) {
		return 0, dispatch.ErrDefiniteFailure
	}
	// gotd requires one process per session directory. Locking protects both
	// successive one-shot worker invocations and accidental same-host replicas.
	// Operators must give different session roots to replicas on other hosts.
	dir := filepath.Join(c.sessionRoot, claim.BotID)
	if err := privateDir(c.sessionRoot); err != nil {
		return 0, errors.New("MTProto session root unavailable")
	}
	unlock, err := lockSession(dir)
	if err != nil {
		return 0, errors.New("MTProto session unavailable")
	}
	defer unlock()
	sendCtx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	client, err := c.start(sendCtx, c.appID, c.appHash, token, dir)
	if err != nil {
		return 0, errors.New("MTProto connection unavailable")
	}
	defer func() { _ = client.Close() }()
	updates, err := client.SendMessage(sendCtx, &tg.MessagesSendMessageRequest{
		Peer: peer, Message: claim.Text, RandomID: claim.RandomID,
	})
	if err != nil {
		if delay, ok := tgerr.AsFloodWait(err); ok {
			if delay < time.Second {
				delay = time.Second
			}
			return 0, dispatch.RateLimitError{Delay: delay}
		}
		// A timeout, server error, or RANDOM_ID_DUPLICATE can follow a send.
		// The caller keeps an uncertain receipt and retries this random_id.
		return 0, errors.New("MTProto send outcome unknown")
	}
	messageID, ok := messageIDFromUpdates(updates, claim.RandomID)
	if !ok {
		return 0, errors.New("MTProto response had no matching message ID")
	}
	return int64(messageID), nil
}

func safeBotID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i, ch := range id {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if ch != '-' {
				return false
			}
			continue
		}
		if !strings.ContainsRune("0123456789abcdefABCDEF", ch) {
			return false
		}
	}
	return true
}

func lockSession(dir string) (func(), error) {
	if err := privateDir(dir); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		return nil, err
	}
	return func() {
		_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		_ = file.Close()
	}, nil
}

func privateDir(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return errors.New("MTProto session directory must be private")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(currentEUID()) {
		return errors.New("MTProto session directory must be owned by worker")
	}
	return nil
}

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
