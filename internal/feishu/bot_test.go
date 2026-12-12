package feishu

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestSendSigned(t *testing.T) {
	hook := "https://open.feishu.cn/open-apis/bot/v2/hook/example"
	if !ValidURL(hook) || ValidURL(hook+"?query") || ValidURL("https://example.org/hook") {
		t.Fatal("URL validation")
	}
	raw, err := payload("text", "example-secret", time.Unix(1234567890, 0))
	var data map[string]any
	if err != nil || json.Unmarshal(raw, &data) != nil || data["sign"] != "m3muk4bwqUtqajlMKndqsGwIR9GECQM5ERt08mKKe6c=" {
		t.Fatal("bad signature")
	}
	for _, result := range []string{`{"code":0}`, `{"code":123}`, `{}`} {
		client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
			b, err := io.ReadAll(req.Body)
			if err != nil || !strings.Contains(string(b), "sign") || strings.Contains(string(b), "example-secret") || req.Method != "POST" {
				t.Fatal("unexpected body")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(result))}, nil
		})}
		err := send(context.Background(), client, hook, "example-secret", "result")
		if (err == nil) != (result == `{"code":0}`) {
			t.Fatal(err)
		}
	}
}
