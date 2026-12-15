// Package feishu posts a minimal status update to a single group bot.
package feishu

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"
)

var allowed = regexp.MustCompile(`^https://open\.feishu\.cn/open-apis/bot/v2/hook/[a-zA-Z0-9_-]+$`)

func ValidURL(hook string) bool { return allowed.MatchString(hook) }

func payload(text, secret string, now time.Time) ([]byte, error) {
	data := map[string]any{"msg_type": "text", "content": map[string]string{"text": text}}
	if secret != "" {
		ts := strconv.FormatInt(now.Unix(), 10)
		mac := hmac.New(sha256.New, []byte(ts+"\n"+secret))
		data["timestamp"] = ts
		data["sign"] = base64.StdEncoding.EncodeToString(mac.Sum(nil))
	}
	return json.Marshal(data)
}

func Send(ctx context.Context, hook, secret, text string) error {
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return send(ctx, client, hook, secret, text)
}

func send(ctx context.Context, client *http.Client, hook, secret, text string) error {
	if !ValidURL(hook) {
		return errors.New("invalid Feishu bot URL")
	}
	b, err := payload(text, secret, time.Now())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook, bytes.NewReader(b))
	if err != nil {
		return errors.New("invalid Feishu request")
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := client.Do(req)
	// Errors from http.Client include the secret webhook path. Never log them.
	if err != nil {
		return errors.New("feishu connection failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("feishu HTTP %d", resp.StatusCode)
	}
	var result struct {
		Code   *int `json:"code"`
		Status *int `json:"StatusCode"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&result); err != nil {
		return errors.New("invalid Feishu response")
	}
	if result.Code == nil {
		result.Code = result.Status
	}
	if result.Code == nil {
		return errors.New("missing Feishu response code")
	}
	if *result.Code != 0 {
		return fmt.Errorf("feishu error code %d", *result.Code)
	}
	return nil
}
