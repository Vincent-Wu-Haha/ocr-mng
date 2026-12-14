package feishu

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func fakeClient(fn transport) *client {
	return &client{http: &http.Client{Transport: fn}, token: "fake"}
}

func responseJSON(raw string) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(raw))}, nil
}

func TestTopic(t *testing.T) {
	for _, thread := range []bool{true, false} {
		calls := 0
		var first string
		c := fakeClient(func(req *http.Request) (*http.Response, error) {
			calls++
			var m struct {
				Content, UUID string
				Chat          string `json:"receive_id"`
				Thread        bool   `json:"reply_in_thread"`
			}
			if err := json.NewDecoder(req.Body).Decode(&m); err != nil {
				t.Fatal(err)
			}
			var content struct{ Text string }
			if err := json.Unmarshal([]byte(m.Content), &content); err != nil {
				t.Fatal(err)
			}
			if m.UUID == "" || req.Header.Get("Authorization") != "Bearer fake" || req.Method != "POST" {
				t.Fatal("bad request")
			}
			mention := `<at user_id="ou_test">负责人</at> `
			if calls == 1 {
				first = m.UUID
				root := "result"
				if !thread {
					root = mention + root
				}
				if req.URL.Query().Get("receive_id_type") != "chat_id" || m.Chat != "oc_team" || content.Text != root || m.Thread {
					t.Fatal("wrong root")
				}
				return responseJSON(`{"code":0,"data":{"message_id":"om_root"}}`)
			}
			if req.URL.Path != "/open-apis/im/v1/messages/om_root/reply" || content.Text != mention+"follow" || !m.Thread || m.UUID == first {
				t.Fatal("wrong reply")
			}
			return responseJSON(`{"code":0}`)
		})
		if err := c.deliver(t.Context(), Route{ChatID: "oc_team", MemberID: "ou_test", Thread: thread}, "result", "follow", "run"); err != nil {
			t.Fatal(err)
		}
		if thread && calls != 2 || !thread && calls != 1 {
			t.Fatal("wrong count")
		}
	}
}

func TestFeishuDirectory(t *testing.T) {
	calls := 0
	c := fakeClient(func(req *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return responseJSON(`{"code":0,"data":{"items":[{"chat_id":"oc_1","name":"One"}],"has_more":true,"page_token":"a+b"}}`)
		}
		if calls == 2 {
			if req.URL.Query().Get("page_token") != "a+b" {
				t.Fatal("wrong page")
			}
			return responseJSON(`{"code":0,"data":{"items":[{"chat_id":"oc_2","name":"Two"}]}}`)
		}
		if req.URL.Query().Get("member_id_type") != "open_id" || !strings.HasSuffix(req.URL.Path, "chats/oc_2/members") {
			t.Fatal("wrong membership query")
		}
		return responseJSON(`{"code":0,"data":{"items":[{"member_id":"ou_2","name":"Name"}]}}`)
	})
	groups, err := c.list(t.Context(), "")
	if err != nil || len(groups) != 2 || groups[1].ID != "oc_2" {
		t.Fatal(groups, err)
	}
	members, err := c.list(t.Context(), groups[1].ID)
	if err != nil || len(members) != 1 || members[0].ID != "ou_2" {
		t.Fatal(members, err)
	}
}

func TestNoReplyOnFailure(t *testing.T) {
	for _, raw := range []string{`{"code":1,"msg":"private"}`, `{"code":0}`} {
		calls := 0
		c := fakeClient(func(req *http.Request) (*http.Response, error) { calls++; return responseJSON(raw) })
		err := c.deliver(t.Context(), Route{Thread: true}, "result", "follow", "key")
		if err == nil || calls != 1 || strings.Contains(err.Error(), "private") {
			t.Fatal(err)
		}
	}
}
