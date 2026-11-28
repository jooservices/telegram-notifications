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
		return errors.New("telegram rejected validation")
	}
	var decoded envelope
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&decoded); err != nil {
		return registry.ErrValidationUnavailable
	}
	if !decoded.OK {
		return errors.New("telegram rejected validation")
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
		return registry.BotIdentity{}, err
	}
	if !result.IsBot || result.ID <= 0 {
		return registry.BotIdentity{}, registry.ErrInvalidBot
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
		return registry.ChatIdentity{}, err
	}
	if chat.ID == 0 || !validChatType(chat.Type) {
		return registry.ChatIdentity{}, registry.ErrInvalidDestination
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
			return registry.ChatIdentity{}, err
		}
		if !canSend(chat.Type, member.Status, member.CanPostMessages, member.CanSendMessages, member.IsMember, chat.Permissions.CanSendMessages) {
			return registry.ChatIdentity{}, registry.ErrInvalidDestination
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
