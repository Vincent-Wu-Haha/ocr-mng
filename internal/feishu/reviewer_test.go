package feishu

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestRequestReview(t *testing.T) {
	app := App{ID: "cli_test", Secret: "secret", AuthorIDs: map[string]string{"known@example.org": "ou_author"}}
	base := Route{Enabled: true, AppID: app.ID, ChatID: "oc_team", ByAuthor: true, Thread: true, ArchitectureMemberID: "ou_arch"}
	const text = "请审查 team/app #42\nhttps://git.example/team/app/pulls/42"
	for _, tc := range []struct {
		name, reviewer, email string
		wantSent, wantErr     bool
	}{
		{"second owner", "ou_owner", "known@example.org", true, false},
		{"mapped author", "ou_owner", " Known@Example.org ", true, false},
		{"unmapped author", "ou_owner", "unknown@example.org", true, false},
		{"self via mapping", "ou_author", "known@example.org", false, false},
		{"self via lookup", "ou_owner", "owner@example.org", false, false},
		{"left group", "ou_left", "known@example.org", false, true},
		{"membership failure", "ou_owner", "known@example.org", false, true},
		{"lookup failure", "ou_owner", "lookup@example.org", false, true},
		{"message failure", "ou_owner", "known@example.org", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := http.DefaultTransport
			t.Cleanup(func() { http.DefaultTransport = old })
			route := base
			route.ReviewerID = tc.reviewer
			if tc.name == "second owner" {
				route.ReviewerID = "ou_author"
				route.SecondReviewerID = tc.reviewer
			}
			var uuids []string
			http.DefaultTransport = transport(func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case "/open-apis/auth/v3/tenant_access_token/internal":
					return responseJSON(`{"code":0,"tenant_access_token":"fake"}`)
				case "/open-apis/contact/v3/users/batch_get_id":
					switch tc.email {
					case "unknown@example.org":
						return responseJSON(`{"code":0,"data":{"user_list":[]}}`)
					case "owner@example.org":
						return responseJSON(`{"code":0,"data":{"user_list":[{"email":"owner@example.org","user_id":"ou_owner"}]}}`)
					case "lookup@example.org":
						return responseJSON(`{"code":99991672}`)
					default:
						t.Fatal("unexpected directory lookup")
					}
				case "/open-apis/im/v1/chats/oc_team/members":
					if tc.name == "membership failure" {
						return responseJSON(`{"code":1000}`)
					}
					return responseJSON(`{"code":0,"data":{"items":[{"member_id":"ou_author"},{"member_id":"ou_owner"}]}}`)
				case "/open-apis/im/v1/messages":
					var m map[string]string
					if err := json.NewDecoder(req.Body).Decode(&m); err != nil {
						t.Fatal(err)
					}
					var content struct{ Text string }
					if err := json.Unmarshal([]byte(m["content"]), &content); err != nil {
						t.Fatal(err)
					}
					if req.Method != "POST" || req.Header.Get("Authorization") != "Bearer fake" || req.URL.Query().Get("receive_id_type") != "open_id" || m["receive_id"] != "ou_owner" || m["msg_type"] != "text" || content.Text != text || m["uuid"] == "" {
						t.Fatal("incorrect private message or recipient")
					}
					uuids = append(uuids, m["uuid"])
					if tc.name == "message failure" {
						return responseJSON(`{"code":1001,"msg":"private"}`)
					}
					return responseJSON(`{"code":0,"data":{"message_id":"om_private"}}`)
				}
				t.Fatal("unexpected endpoint")
				return nil, nil
			})
			send := func(key string) {
				t.Helper()
				sent, err := app.RequestReview(t.Context(), route, tc.reviewer, tc.email, text, key)
				if sent != tc.wantSent || (err != nil) != tc.wantErr || err != nil && strings.Contains(err.Error(), "private") {
					t.Fatal(sent, err)
				}
			}
			send("request:1")
			if tc.wantSent {
				send("request:1")
				send("request:2")
				if len(uuids) != 3 || uuids[0] != uuids[1] || uuids[1] == uuids[2] {
					t.Fatal("unstable idempotency key")
				}
			} else if tc.name == "message failure" {
				if len(uuids) != 1 {
					t.Fatal("unexpected fallback")
				}
			} else if len(uuids) > 0 {
				t.Fatal("unexpected delivery")
			}
		})
	}
}

func TestRequestReviewRejectsInvalidRoute(t *testing.T) {
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = transport(func(req *http.Request) (*http.Response, error) {
		t.Fatal("unexpected network call")
		return nil, nil
	})
	app := App{ID: "cli_test", Secret: "secret"}
	for _, tc := range []struct {
		enabled       bool
		app, chat, id string
	}{
		{false, app.ID, "oc_team", "ou_owner"},
		{true, "cli_other", "oc_team", "ou_owner"},
		{true, app.ID, "oc_team", "all"},
		{true, app.ID, "oc_team", "ou_other"},
		{true, app.ID, "", "ou_owner"},
	} {
		r := Route{Enabled: tc.enabled, AppID: tc.app, ChatID: tc.chat, ReviewerID: "ou_owner", SecondReviewerID: "ou_second"}
		if sent, err := app.RequestReview(t.Context(), r, tc.id, "author@example.org", "text", "key"); sent || err == nil {
			t.Fatal("invalid route accepted")
		}
	}
}

func TestReviewerValidation(t *testing.T) {
	for _, tc := range []struct {
		first, second, chat string
		valid               bool
	}{
		{"ou_one", "", "oc_team", true},
		{"", "ou_two", "oc_team", true},
		{"ou_one", "ou_two", "oc_team", true},
		{"ou_one", "ou_one", "oc_team", false},
		{"all", "", "oc_team", false},
		{"", "all", "oc_team", false},
		{"ou_one", "", "", false},
		{"", "ou_two", "", false},
		{"", "", "oc_team", false},
	} {
		r := Route{AppID: "cli_test", Enabled: true, Message: DefaultMessage, ChatID: tc.chat, ByAuthor: true, ReviewerID: tc.first, SecondReviewerID: tc.second}
		if err := r.Validate(); (err == nil) != tc.valid {
			t.Errorf("first=%q second=%q chat=%q: %v", tc.first, tc.second, tc.chat, err)
		}
	}
	r := Route{AppID: "cli_test", ChatID: "oc_team", Enabled: true, Message: DefaultMessage, OnSuccess: true}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(r)
	if err != nil || strings.Contains(string(raw), "ReviewerID") {
		t.Fatal("unexpected change to an old route", err)
	}
}
