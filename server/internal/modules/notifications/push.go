package notifications

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ErrInvalidPushToken signals that the upstream push provider permanently
// rejected the registration token (unregistered / invalid), so the caller
// should revoke that token.
var ErrInvalidPushToken = errors.New("invalid or unregistered push token")

type PushMessage struct {
	Token string
	Title string
	Body  string
	Data  map[string]string
}

type PushSender interface {
	Send(ctx context.Context, msg PushMessage) error
}

// NoopPushSender drops pushes cleanly when FCM is not configured.
type NoopPushSender struct{}

func (NoopPushSender) Send(context.Context, PushMessage) error { return nil }

// FCMSender sends push notifications via Firebase Cloud Messaging HTTP v1 API.
type FCMSender struct {
	Endpoint    string
	ProjectID   string
	AccessToken func(ctx context.Context) (string, error)
	Client      *http.Client
}

func (f *FCMSender) Send(ctx context.Context, msg PushMessage) error {
	if f == nil || (strings.TrimSpace(f.Endpoint) == "" && strings.TrimSpace(f.ProjectID) == "") {
		return nil
	}
	endpoint := strings.TrimSpace(f.Endpoint)
	if endpoint == "" {
		endpoint = fmt.Sprintf("https://fcm.googleapis.com/v1/projects/%s/messages:send", f.ProjectID)
	}
	bodyBytes, err := json.Marshal(map[string]any{
		"message": map[string]any{
			"token": msg.Token,
			"notification": map[string]string{
				"title": msg.Title,
				"body":  msg.Body,
			},
			"data": msg.Data,
		},
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if f.AccessToken != nil {
		tok, err := f.AccessToken(ctx)
		if err != nil {
			return err
		}
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
	}
	client := f.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	upper := strings.ToUpper(string(raw))
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone ||
		strings.Contains(upper, "UNREGISTERED") || strings.Contains(upper, "INVALID_ARGUMENT") {
		return fmt.Errorf("%w: status=%d", ErrInvalidPushToken, resp.StatusCode)
	}
	return fmt.Errorf("fcm status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
}
