package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jooservices/telegram-notifications/internal/registry"
)

type Client struct {
	baseURL string
	http    *http.Client
}

var _ registry.Telegram = (*Client)(nil)

func New(baseURL string) *Client {
	return &Client{baseURL: strings.TrimRight(baseURL, "/"), http: &http.Client{Timeout: 5 * time.Second}}
}

type envelope struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result"`
}

// errRejected means Telegram answered but refused the request; callers turn it into a curated reason.
var errRejected = errors.New("telegram rejected the request")

func (c *Client) call(ctx context.Context, token, method string, payload any, result any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return registry.ErrValidationUnavailable
	}
	endpoint := c.baseURL + "/bot" + url.PathEscape(token) + "/" + method
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return registry.ErrValidationUnavailable
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return registry.ErrValidationUnavailable
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode >= 500 || response.StatusCode == http.StatusTooManyRequests {
		return registry.ErrValidationUnavailable
	}
	if response.StatusCode != http.StatusOK {
		return errRejected
	}
	var decoded envelope
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&decoded); err != nil {
		return registry.ErrValidationUnavailable
	}
	if !decoded.OK {
		return errRejected
	}
	if err := json.Unmarshal(decoded.Result, result); err != nil {
		return registry.ErrValidationUnavailable
	}
	return nil
}

func (c *Client) ValidateBot(ctx context.Context, token string) (registry.BotIdentity, error) {
	var result struct {
		ID       int64  `json:"id"`
		IsBot    bool   `json:"is_bot"`
		Username string `json:"username"`
	}
	if err := c.call(ctx, token, "getMe", struct{}{}, &result); err != nil {
		return registry.BotIdentity{}, reason(err, registry.ErrInvalidBot, "Telegram did not accept this bot token")
	}
	if !result.IsBot || result.ID <= 0 {
		return registry.BotIdentity{}, &registry.Rejection{Kind: registry.ErrInvalidBot, Reason: "the token does not belong to a bot"}
	}
	return registry.BotIdentity{TelegramID: result.ID, Username: result.Username}, nil
}

func (c *Client) ValidateDestination(ctx context.Context, token, chatID string, botID int64) (registry.ChatIdentity, error) {
	var chat struct {
		ID          int64  `json:"id"`
		Type        string `json:"type"`
		Permissions struct {
			CanSendMessages bool `json:"can_send_messages"`
		} `json:"permissions"`
	}
	if err := c.call(ctx, token, "getChat", map[string]string{"chat_id": chatID}, &chat); err != nil {
		return registry.ChatIdentity{}, reason(err, registry.ErrInvalidDestination, "Telegram cannot find this chat, or the bot is not in it")
	}
	if chat.ID == 0 || !validChatType(chat.Type) {
		return registry.ChatIdentity{}, &registry.Rejection{Kind: registry.ErrInvalidDestination, Reason: "this kind of chat cannot receive notifications"}
	}
	if chat.Type != "private" {
		var member struct {
			Status          string `json:"status"`
			CanPostMessages bool   `json:"can_post_messages"`
			CanSendMessages bool   `json:"can_send_messages"`
			IsMember        bool   `json:"is_member"`
		}
		payload := map[string]any{"chat_id": chat.ID, "user_id": botID}
		if err := c.call(ctx, token, "getChatMember", payload, &member); err != nil {
			return registry.ChatIdentity{}, reason(err, registry.ErrInvalidDestination, "Telegram cannot confirm the bot's membership of this chat")
		}
		if !canSend(chat.Type, member.Status, member.CanPostMessages, member.CanSendMessages, member.IsMember, chat.Permissions.CanSendMessages) {
			return registry.ChatIdentity{}, &registry.Rejection{Kind: registry.ErrInvalidDestination, Reason: "the bot cannot post in this chat: make it a member with the right to send messages, or an administrator of a channel"}
		}
	}
	return registry.ChatIdentity{ChatID: strconv.FormatInt(chat.ID, 10), Type: chat.Type}, nil
}

func validChatType(chatType string) bool {
	switch chatType {
	case "private", "group", "supergroup", "channel":
		return true
	default:
		return false
	}
}

func canSend(chatType, status string, canPost, canSendText, isMember, defaultCanSend bool) bool {
	if chatType == "private" {
		return true
	}
	if chatType == "channel" {
		return status == "creator" || (status == "administrator" && canPost)
	}
	switch status {
	case "creator", "administrator":
		return true
	case "member":
		return defaultCanSend
	case "restricted":
		return isMember && canSendText
	default:
		return false
	}
}

// reason turns a refusal by Telegram into a curated Rejection; every other error is passed on unchanged.
func reason(err, kind error, text string) error {
	if errors.Is(err, errRejected) {
		return &registry.Rejection{Kind: kind, Reason: text}
	}
	return err
}
