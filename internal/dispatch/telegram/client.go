package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jooservices/telegram-notifications/internal/dispatch"
	"github.com/jooservices/telegram-notifications/internal/registry"
)

type Client struct {
	baseURL string
	http    *http.Client
	box     *registry.AESBox
}

var _ dispatch.Gateway = (*Client)(nil)

func New(baseURL string, box *registry.AESBox) *Client {
	return &Client{baseURL: strings.TrimRight(baseURL, "/"), http: &http.Client{Timeout: 10 * time.Second}, box: box}
}

func (c *Client) Send(ctx context.Context, claim dispatch.Claim) (int64, error) {
	token, err := c.box.Open(claim.BotSecret)
	if err != nil {
		return 0, dispatch.ErrDefiniteFailure
	}
	form := url.Values{"chat_id": {claim.ChatID}, "text": {claim.Text}}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/bot"+url.PathEscape(token)+"/sendMessage", strings.NewReader(form.Encode()))
	if err != nil {
		return 0, errors.New("cannot create Telegram request")
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := c.http.Do(request)
	if err != nil {
		return 0, errors.New("telegram send outcome unknown")
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == http.StatusTooManyRequests {
		var limited struct {
			Parameters struct {
				RetryAfter int `json:"retry_after"`
			} `json:"parameters"`
		}
		if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&limited); err != nil || limited.Parameters.RetryAfter < 1 {
			return 0, dispatch.RateLimitError{Delay: time.Second}
		}
		seconds := limited.Parameters.RetryAfter
		if int64(seconds) > math.MaxInt64/int64(time.Second) {
			seconds = int(math.MaxInt64 / int64(time.Second))
		}
		return 0, dispatch.RateLimitError{Delay: time.Duration(seconds) * time.Second}
	}
	if response.StatusCode >= 400 && response.StatusCode < 500 {
		return 0, dispatch.ErrDefiniteFailure
	}
	var result struct {
		OK     bool `json:"ok"`
		Result struct {
			MessageID int64 `json:"message_id"`
		} `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&result); err != nil {
		return 0, errors.New("telegram send outcome unknown")
	}
	if response.StatusCode == http.StatusOK && !result.OK {
		return 0, dispatch.ErrDefiniteFailure
	}
	if response.StatusCode != http.StatusOK || result.Result.MessageID <= 0 {
		return 0, errors.New("telegram send outcome unknown")
	}
	return result.Result.MessageID, nil
}
