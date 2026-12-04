package platforms

import "testing"

func TestAccessPolicy(t *testing.T) {
	tests := []struct {
		name, raw string
		message   InboundMessage
		want      bool
	}{
		{name: "legacy private", raw: "{}", want: true},
		{name: "group default", raw: "{}", message: InboundMessage{IsGroup: true}},
		{name: "mentioned group", raw: "{}", message: InboundMessage{IsGroup: true, IsMentioned: true}, want: true},
		{name: "free group", raw: `{"freeResponseChats":"a, b\nc"}`, message: InboundMessage{IsGroup: true, ChatID: "c"}, want: true},
		{name: "open group", raw: `{"requireMention":false}`, message: InboundMessage{IsGroup: true}, want: true},
		{name: "closed private", raw: `{"allowAllUsers":false}`},
		{name: "configured list with no valid IDs", raw: `{"allowedUsers":","}`},
		{name: "whitelist takes precedence over open", raw: `{"allowAllUsers":true,"allowedUsers":"alice"}`, message: InboundMessage{SenderID: "bob"}},
		{name: "listed user with allow-all off", raw: `{"allowAllUsers":false,"allowedUsers":"alice, bob\ncarol"}`, message: InboundMessage{SenderID: "bob"}, want: true},
		{name: "whitelist and mention", raw: `{"allowedUsers":"alice"}`, message: InboundMessage{IsGroup: true, SenderID: "alice"}},
		{name: "free chat does not skip whitelist", raw: `{"allowedUsers":"alice","freeResponseChats":"b"}`, message: InboundMessage{IsGroup: true, ChatID: "b", SenderID: "bob"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			policy, err := ParseAccessPolicy(tc.raw)
			if err != nil || policy.Allows(tc.message) != tc.want {
				t.Fatalf("policy = %+v, err = %v, want allows=%v", policy, err, tc.want)
			}
		})
	}
	policy, err := ParseAccessPolicy(`{"homeChannel":"  room "}`)
	if err != nil || policy.HomeChannel != "room" {
		t.Fatalf("home channel = %q, err = %v", policy.HomeChannel, err)
	}
	if _, err := ParseAccessPolicy(`{"allowedUsers":true}`); err == nil {
		t.Fatal("accepted malformed access policy")
	}
}

func TestAccessPolicyToolProgress(t *testing.T) {
	for raw, want := range map[string]bool{
		`{}`:                         false,
		`{"showToolProgress":false}`: false,
		`{"showToolProgress":true}`:  true,
	} {
		policy, err := ParseAccessPolicy(raw)
		if err != nil || policy.ShowToolProgress != want {
			t.Fatalf("access policy %s: showToolProgress = %v, err = %v", raw, policy.ShowToolProgress, err)
		}
	}
}
