// Command mtproto is an isolated, opt-in proof harness. Production packages do
// not import it. It never prints credentials or notification text.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gotd/td/telegram/bot"
	"github.com/gotd/td/tg"
)

type attemptRecord struct {
	At        time.Time `json:"at"`
	RandomID  int64     `json:"random_id"`
	Outcome   string    `json:"outcome"`
	MessageID int       `json:"message_id,omitempty"`
}

func main() {
	phase := flag.String("phase", "", "init or send")
	stateDir := flag.String("state-dir", "", "directory for durable proof identity and safe outcomes")
	sessionDir := flag.String("session-dir", "", "private gotd session directory; use a different directory per concurrent process")
	cancelAfter := flag.Duration("cancel-after", 0, "cancel the send call after this duration to exercise an ambiguous result")
	dropResult := flag.Bool("drop-result", false, "discard an acknowledged result to model a lost client-visible response")
	live := flag.Bool("live", false, "required for any real Telegram send")
	flag.Parse()
	if err := run(*phase, *stateDir, *sessionDir, *cancelAfter, *dropResult, *live); err != nil {
		// Error details from Telegram or the environment may contain secrets.
		fmt.Fprintln(os.Stderr, "proof attempt failed; inspect safe outcome and local configuration")
		os.Exit(1)
	}
}

func run(phase, dir, sessionDir string, cancelAfter time.Duration, dropResult, live bool) error {
	target := os.Getenv("POC_TARGET")
	message := os.Getenv("POC_TEXT")
	if !strings.HasPrefix(target, "@") || message == "" {
		return errors.New("POC_TARGET must be an @username and POC_TEXT is required")
	}
	if phase == "init" {
		state, err := createState(dir, target, message)
		if err == nil {
			fmt.Printf("proof identity persisted: random_id=%d\n", state.RandomID)
		}
		return err
	}
	if phase != "send" || !live || dir == "" || sessionDir == "" {
		return errors.New("send requires --live, --state-dir and --session-dir")
	}
	state, err := loadState(dir, target, message)
	if err != nil {
		return err
	}
	appID, err := strconv.Atoi(os.Getenv("POC_APP_ID"))
	if err != nil || appID <= 0 || os.Getenv("POC_APP_HASH") == "" || os.Getenv("POC_BOT_TOKEN") == "" {
		return errors.New("dedicated bot and app credentials are required")
	}
	if err := privateDir(sessionDir); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	client, err := bot.Start(ctx, appID, os.Getenv("POC_APP_HASH"), os.Getenv("POC_BOT_TOKEN"), bot.Options{Dir: sessionDir})
	if err != nil {
		return err
	}
	defer client.Close()
	peer, err := client.Peers().Resolve(ctx, target)
	if err != nil {
		return err
	}
	sendCtx := ctx
	if cancelAfter > 0 {
		var stop context.CancelFunc
		sendCtx, stop = context.WithTimeout(ctx, cancelAfter)
		defer stop()
	}
	updates, sendErr := client.API().MessagesSendMessage(sendCtx, &tg.MessagesSendMessageRequest{
		Peer: peer.InputPeer(), Message: message, RandomID: state.RandomID,
	})
	outcome := "acknowledged"
	if sendErr != nil {
		outcome = "unknown"
		if strings.Contains(sendErr.Error(), "RANDOM_ID_DUPLICATE") {
			outcome = "duplicate_inflight"
		}
	} else if dropResult {
		outcome = "simulated_response_loss"
	}
	attempt := attemptRecord{At: time.Now().UTC(), RandomID: state.RandomID, Outcome: outcome}
	if sendErr == nil {
		attempt.MessageID, _ = messageIDFromUpdates(updates, state.RandomID)
	}
	if err := appendAttempt(dir, attempt); err != nil {
		return err
	}
	fmt.Printf("attempt recorded: random_id=%d outcome=%s\n", state.RandomID, outcome)
	return nil // Unknown is evidence, never proof of a failed or successful send.
}

func appendAttempt(dir string, attempt attemptRecord) error {
	data, err := json.Marshal(attempt)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(dir, "attempts.jsonl"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err := file.Write(append(data, '\n')); err != nil {
		return err
	}
	return file.Sync()
}
