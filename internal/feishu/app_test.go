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

func TestArchitectureMemberValidation(t *testing.T) {
	r := Route{Message: DefaultMessage, ByAuthor: true, ArchitectureMemberID: "ou_arch"}
	if r.Validate() == nil {
		t.Fatal("architecture member without chat accepted")
	}
	r.ChatID = "oc_team"
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	r.ArchitectureMemberID = "all"
	if r.Validate() == nil {
		t.Fatal("invalid architecture member accepted")
	}
}

func TestArchitectureDelivery(t *testing.T) {
	app := App{ID: "cli_demo", Secret: "demo", AuthorIDs: map[string]string{"user@example.org": "ou_author", "left@example.org": "ou_left"}}
	const author = `<at user_id="ou_author">提交作者</at> `
	const arch = `<at user_id="ou_arch">架构负责人</at> `
	const fixed = `<at user_id="ou_fixed">负责人</at> `
	for _, tc := range []struct {
		name, email, owner, architect string
		normal, rootOnly              bool
		mentions, wantError           string
	}{
		{"additional", "user@example.org", "", "ou_arch", false, false, author + arch, ""},
		{"ordinary", "user@example.org", "", "ou_arch", true, false, author, ""},
		{"disabled", "user@example.org", "", "", false, false, author, ""},
		{"same", "user@example.org", "", "ou_author", false, false, author, ""},
		{"unknown author", "", "", "ou_arch", false, false, arch, "提交作者"},
		{"directory failure", "other@example.org", "", "ou_arch", false, false, arch, "提交作者"},
		{"author left", "left@example.org", "", "ou_arch", false, false, arch, "提交作者"},
		{"architect left", "user@example.org", "", "ou_left", false, false, author, "架构负责人"},
		{"neither", "", "", "ou_left", false, false, "", "架构负责人"},
		{"fixed root", "", "ou_fixed", "ou_arch", false, true, fixed + arch, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := http.DefaultTransport
			t.Cleanup(func() { http.DefaultTransport = old })
			lists := 0
			var messages []string
			http.DefaultTransport = transport(func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case "/open-apis/auth/v3/tenant_access_token/internal":
					return responseJSON(`{"code":0,"tenant_access_token":"fake"}`)
				case "/open-apis/im/v1/chats/oc_team/members":
					lists++
					return responseJSON(`{"code":0,"data":{"items":[{"member_id":"ou_author"},{"member_id":"ou_arch"}]}}`)
				case "/open-apis/contact/v3/users/batch_get_id":
					return responseJSON(`{"code":99991672}`)
				case "/open-apis/im/v1/messages", "/open-apis/im/v1/messages/om_root/reply":
					if (len(messages) == 0) == strings.HasSuffix(req.URL.Path, "/reply") {
						t.Fatal("unexpected root/reply order")
					}
					var m struct{ Content string }
					if err := json.NewDecoder(req.Body).Decode(&m); err != nil {
						t.Fatal(err)
					}
					var msg struct{ Text string }
					if err := json.Unmarshal([]byte(m.Content), &msg); err != nil {
						t.Fatal(err)
					}
					messages = append(messages, msg.Text)
					return responseJSON(`{"code":0,"data":{"message_id":"om_root"}}`)
				default:
					t.Fatalf("unexpected request %s", req.URL.Path)
					return nil, nil
				}
			})
			r := Route{AppID: app.ID, ChatID: "oc_team", Enabled: true, OnSuccess: true, Thread: !tc.rootOnly, Message: DefaultMessage, Reply: DefaultReply, ByAuthor: tc.owner == "", MemberID: tc.owner, ArchitectureMemberID: tc.architect}
			send := app.DeliverArchitecture
			if tc.normal {
				send = app.Deliver
			}
			err := send(t.Context(), r, "result", "follow", "run", tc.email)
			if (err == nil) != (tc.wantError == "") || (err != nil && !strings.Contains(err.Error(), tc.wantError)) {
				t.Fatalf("error = %v, want %q", err, tc.wantError)
			}
			want := "result"
			if tc.rootOnly {
				want = tc.mentions + want
			} else if tc.mentions != "" {
				want += "\n" + tc.mentions + "follow"
			}
			if got := strings.Join(messages, "\n"); got != want || lists != 1 {
				t.Fatalf("messages %q, want %q, membership queries %d", got, want, lists)
			}
		})
	}
}
