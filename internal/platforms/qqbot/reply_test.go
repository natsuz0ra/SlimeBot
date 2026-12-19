package qqbot

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"slimebot/internal/configstore"
	"slimebot/internal/domain"
	"slimebot/internal/platforms"
	"slimebot/internal/platforms/platformtest"
)

func TestActiveContinuationConfigDefaultsAndKeepsExplicitFalse(t *testing.T) {
	const oldAuth = `{"appId":"fixture","clientSecret":"fixture-secret"}`
	const newAuth = `{"appId":"fixture","clientSecret":"fixture-secret","allowProactiveContinuation":false}`
	for _, raw := range []string{oldAuth, newAuth} {
		rt, err := NewRuntimeAdapter(raw, platforms.AdapterDeps{})
		if err != nil || rt.(*adapter).cfg.AllowProactiveContinuation != (raw == oldAuth) {
			t.Fatalf("incorrect runtime default, err=%v", err)
		}
		for chat, limit := range map[string]int{"c2c:u": 4, "group:g": 5, "channel:c": 0, "dms:d": 0} {
			policy := rt.(*adapter).ReplyPolicy(chat)
			if policy.PassiveLimit != limit || policy.ProactiveContinuation != (limit > 0 && raw == oldAuth) {
				t.Fatalf("%s policy: %+v", chat, policy)
			}
		}
	}
	if err := platforms.ValidateAuthConfig("qqbot", strings.Replace(newAuth, "false", `"false"`, 1)); err == nil {
		t.Fatal("string value passed boolean validation")
	}

	path := filepath.Join(t.TempDir(), "config.json")
	store, err := configstore.Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	item, err := store.CreateMessagePlatformConfig(t.Context(), domain.MessagePlatformConfig{Platform: "qqbot", AuthConfigJSON: oldAuth})
	if err != nil {
		t.Fatal(err)
	}
	item.AuthConfigJSON = newAuth
	if err := store.UpdateMessagePlatformConfig(t.Context(), item.ID, *item); err != nil {
		t.Fatal(err)
	}
	reopened, err := configstore.Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := reopened.GetMessagePlatformConfigByPlatform(t.Context(), "qqbot")
	if err != nil {
		t.Fatal(err)
	}
	public, _ := platforms.SanitizeAuthConfig("qqbot", saved.AuthConfigJSON)
	rt, err := NewRuntimeAdapter(saved.AuthConfigJSON, platforms.AdapterDeps{})
	if err != nil || rt.(*adapter).cfg.AllowProactiveContinuation || !strings.Contains(public, `"allowProactiveContinuation":false`) {
		t.Fatalf("explicit false was not kept across save, projection and reload, err=%v", err)
	}
}

type sentFragment struct {
	qqTextRequest
	path string
}

func replyFixture(t *testing.T, extra string, respond func(http.ResponseWriter, *http.Request, sentFragment, int)) (*adapter, func() []sentFragment) {
	t.Helper()
	var mu sync.Mutex
	var sent []sentFragment
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			fmt.Fprint(w, `{"access_token":"fixture-token","expires_in":3600}`)
			return
		}
		part := sentFragment{path: r.URL.Path}
		if !platformtest.JSON(t, r, &part.qqTextRequest) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		sent = append(sent, part)
		number := len(sent)
		mu.Unlock()
		if respond != nil {
			respond(w, r, part, number)
			return
		}
		fmt.Fprint(w, `{"id":"sent"}`)
	}))
	t.Cleanup(server.Close)
	rt, err := NewRuntimeAdapter(`{"appId":"app","clientSecret":"fixture-secret","markdownSupport":false`+extra+"}", platforms.AdapterDeps{})
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	a.api, a.oauth, a.client = server.URL, server.URL+"/token", platformtest.Client(t, server)
	return a, func() []sentFragment {
		mu.Lock()
		defer mu.Unlock()
		return append([]sentFragment(nil), sent...)
	}
}

func (a *adapter) bindTestReply(chat, id string, receivedAt time.Time) map[string]string {
	r := &reply{id: id, receivedAt: receivedAt}
	a.replies.Put(chat+"\x00"+id, r)
	a.latest.Put(chat, r)
	return map[string]string{"messageID": id}
}

func TestPassiveFragmentBudgetAndActiveContinuation(t *testing.T) {
	for _, tc := range []struct {
		name, chat, path string
		limit            int
	}{
		{"private", "c2c:peer", "/v2/users/peer/messages", 4},
		{"group", "group:room", "/v2/groups/room/messages", 5},
		{"channel", "channel:room", "/channels/room/messages", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, packets := replyFixture(t, "", nil)
			meta := a.bindTestReply(tc.chat, "inbound", time.Now())
			send := func(kind platforms.TurnReplyKind, value string, narration ...string) bool {
				t.Helper()
				ok, err := a.SendTurnReply(t.Context(), tc.chat, platforms.TurnReply{Kind: kind, Text: value, Narration: narration}, meta)
				if err != nil {
					t.Fatal(err)
				}
				return ok
			}
			if send(platforms.TurnProgress, strings.Repeat("字", progressLimit+1)) ||
				!send(platforms.TurnProgress, "checking") || send(platforms.TurnProgress, "another progress") ||
				!send(platforms.TurnInteraction, "approval risk details") {
				t.Fatal("unexpected progress or approval result")
			}
			conclusion := strings.Repeat("甲", 4000) + strings.Repeat("乙", 4000) + strings.Repeat("丙", 4000) + "结论"
			send(platforms.TurnFinal, conclusion, "earlier narration")
			got := packets()
			if tc.limit > 0 && len(got) != 6 || tc.limit == 0 && len(got) != 7 {
				t.Fatalf("packets = %d", len(got))
			}
			var answer strings.Builder
			for i, packet := range got {
				if packet.path != tc.path {
					t.Errorf("packet path = %s", packet.path)
				}
				if tc.limit == 0 {
					if packet.MsgID != "inbound" || packet.MsgSeq != 0 {
						t.Errorf("wrong channel reference in packet %d", i)
					}
				} else if i < tc.limit {
					if packet.MsgID != "inbound" || packet.MsgSeq != uint32(i+1) {
						t.Errorf("wrong passive reference in packet %d", i)
					}
				} else if packet.MsgID != "" || packet.MsgSeq != 0 {
					t.Errorf("active fragment retained a passive reference in packet %d", i)
				}
				if i >= 2 {
					answer.WriteString(packet.Content)
				}
			}
			if tc.limit > 0 && answer.String() != conclusion || tc.limit == 0 && !strings.HasSuffix(answer.String(), conclusion) {
				t.Fatal("final conclusion was lost or reordered")
			}
		})
	}
}

func TestPassiveOnlyFinalReservesTruncationNotice(t *testing.T) {
	a, packets := replyFixture(t, `,"allowProactiveContinuation":false`, nil)
	meta := a.bindTestReply("c2c:peer", "inbound", time.Now())
	text := strings.Repeat("甲", 4000*5)
	delivered, err := a.SendTurnReply(t.Context(), "c2c:peer", platforms.TurnReply{
		Kind: platforms.TurnFinal, Chinese: true, Text: text, Narration: []string{"interrupted narration"},
	}, meta)
	var failure finalDeliveryError
	if delivered || !errors.As(err, &failure) || failure.sent != 4 {
		t.Fatalf("delivery = %v, %v", delivered, err)
	}
	got := packets()
	if len(got) != 4 || strings.Contains(got[0].Content, "narration") || !strings.Contains(got[3].Content, "回复已截断") {
		t.Fatal("expected four conclusive packets with an explicit truncation notice")
	}
	for i, packet := range got {
		if packet.MsgID != "inbound" || packet.MsgSeq != uint32(i+1) || utf8.RuneCountInString(packet.Content) > replyLimit {
			t.Errorf("packet %d exceeded the selected passive limits", i)
		}
	}
}

func TestConcurrentApprovalsRespectEachInboundBudget(t *testing.T) {
	a, packets := replyFixture(t, "", nil)
	const chat = "c2c:peer"
	first := a.bindTestReply(chat, "first", time.Now())
	second := a.bindTestReply(chat, "second", time.Now())
	var wg sync.WaitGroup
	var approved atomic.Int32
	for range 8 {
		wg.Go(func() {
			ok, err := a.SendTurnReply(t.Context(), chat, platforms.TurnReply{Kind: platforms.TurnInteraction, Text: "approval risk details"}, first)
			if ok && err == nil {
				approved.Add(1)
			} else if !errors.Is(err, errReplyQuota) {
				t.Errorf("unexpected approval delivery outcome: %v, %v", ok, err)
			}
		})
	}
	wg.Wait()
	ok, err := a.SendTurnReply(t.Context(), chat, platforms.TurnReply{Kind: platforms.TurnInteraction, Text: "next approval"}, second)
	got := packets()
	if !ok || err != nil || approved.Load() != 4 || len(got) != 5 {
		t.Fatalf("delivered %d first approvals, next=%v, err=%v, %d packets", approved.Load(), ok, err, len(got))
	}
	seq := make(map[uint32]bool)
	for _, packet := range got[:4] {
		if packet.MsgID != "first" || packet.MsgSeq == 0 || seq[packet.MsgSeq] {
			t.Fatal("concurrent packets reused a sequence or reference")
		}
		seq[packet.MsgSeq] = true
	}
	if got[4].MsgID != "second" || got[4].MsgSeq != 1 {
		t.Fatal("the second inbound message did not receive its own budget and sequence")
	}
}

func TestTimeoutConsumesOneSlotAndExpiredBindingDoesNotUseLatest(t *testing.T) {
	a, packets := replyFixture(t, "", func(w http.ResponseWriter, r *http.Request, part sentFragment, _ int) {
		if part.Content == "timeout" {
			<-r.Context().Done()
			return
		}
		fmt.Fprint(w, `{"id":"sent"}`)
	})
	const chat = "c2c:peer"
	expired := a.bindTestReply(chat, "expired", time.Now().Add(-replyLifetime))
	current := a.bindTestReply(chat, "current", time.Now())
	if _, err := a.SendTurnReply(t.Context(), chat, platforms.TurnReply{Kind: platforms.TurnInteraction, Text: "approval"}, expired); !errors.Is(err, errReplyExpired) {
		t.Fatalf("expired reference: %v", err)
	}
	if _, err := a.access(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	if _, err := a.SendTurnReply(ctx, chat, platforms.TurnReply{Kind: platforms.TurnProgress, Text: "timeout"}, current); err == nil || !errors.Is(ctx.Err(), context.DeadlineExceeded) || len(packets()) != 1 {
		t.Fatalf("expected a timeout after the fixture received one packet, err=%v", err)
	}
	text := strings.Repeat("结", 4000*4)
	if ok, err := a.SendTurnReply(t.Context(), chat, platforms.TurnReply{Kind: platforms.TurnFinal, Text: text}, current); !ok || err != nil {
		t.Fatalf("final delivery = %v, %v", ok, err)
	}
	got := packets()
	if len(got) != 5 || got[3].MsgID != "current" || got[3].MsgSeq != 4 || got[4].MsgID != "" {
		t.Fatal("the uncertain packet did not consume one passive slot")
	}
}

func TestScheduledDeliveryDoesNotUseFinalContinuationSwitch(t *testing.T) {
	if spec, ok := platforms.LookupPlatformSpec("qqbot"); !ok || spec.ProactivePushMode != "native" {
		t.Fatal("QQ scheduled delivery must advertise native push")
	}
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprint(enabled), func(t *testing.T) {
			a, packets := replyFixture(t, fmt.Sprintf(`,"allowProactiveContinuation":%t`, enabled), nil)
			a.bindTestReply("c2c:peer", "old", time.Now().Add(-2*replyLifetime))
			meta := map[string]string{platforms.ProactiveMetadataKey: "true"}
			if err := a.SendTextWithContext(t.Context(), "c2c:peer", "scheduled report", meta); err != nil {
				t.Fatal(err)
			}
			got := packets()
			if len(got) != 1 || got[0].Content != "scheduled report" || got[0].MsgID != "" || got[0].MsgSeq != 0 {
				t.Fatal("scheduled proactive delivery changed with the final continuation setting")
			}
		})
	}
}

func TestScheduledGroupIgnoresStaleMetadataAndFreshLatest(t *testing.T) {
	a, packets := replyFixture(t, "", nil)
	a.bindTestReply("group:room", "fresh", time.Now())
	meta := map[string]string{platforms.ProactiveMetadataKey: "true", "messageID": "evicted"}
	if err := a.SendTextWithContext(t.Context(), "group:room", "report", meta); err != nil {
		t.Fatal(err)
	}
	if got := packets(); len(got) != 1 || got[0].MsgID != "" || got[0].MsgSeq != 0 || got[0].path != "/v2/groups/room/messages" {
		t.Fatalf("unexpected delivery: %+v", got)
	}
}

func TestExpiredFinalContinuation(t *testing.T) {
	for _, provider := range []bool{false, true} {
		for _, enabled := range []bool{false, true} {
			t.Run(fmt.Sprintf("provider=%t/enabled=%t", provider, enabled), func(t *testing.T) {
				a, packets := replyFixture(t, fmt.Sprintf(`,"allowProactiveContinuation":%t`, enabled), func(w http.ResponseWriter, _ *http.Request, part sentFragment, _ int) {
					if part.MsgID != "" {
						w.WriteHeader(http.StatusBadRequest)
						fmt.Fprint(w, `{"message":"msg_id has expired"}`)
						return
					}
					fmt.Fprint(w, `{"id":"sent"}`)
				})
				at := time.Now().Add(-replyLifetime)
				want := 0
				if provider {
					at = time.Now()
					want++
				}
				meta := a.bindTestReply("c2c:peer", "old", at)
				_, err := a.SendTurnReply(t.Context(), "c2c:peer", platforms.TurnReply{Kind: platforms.TurnFinal, Text: "answer"}, meta)
				if enabled {
					want++
				}
				got := packets()
				if (err == nil) != enabled || len(got) != want || enabled && (got[want-1].MsgID != "" || got[want-1].Content != "answer") {
					t.Fatalf("packets=%+v err=%v", got, err)
				}
			})
		}
	}
}

func TestProviderQuotaAndActiveRejectionAreNotRetried(t *testing.T) {
	a, packets := replyFixture(t, "", func(w http.ResponseWriter, _ *http.Request, part sentFragment, number int) {
		switch {
		case part.MsgID == "":
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"code":403,"message":"active rejected fixture-secret"}`)
		case number == 2:
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"message":"passive reply quota exceeded"}`)
		default:
			fmt.Fprint(w, `{"id":"sent"}`)
		}
	})
	meta := a.bindTestReply("group:room", "inbound", time.Now())
	text := strings.Repeat("甲", 4000) + strings.Repeat("乙", 4000) + "tail"
	_, err := a.SendTurnReply(t.Context(), "group:room", platforms.TurnReply{Kind: platforms.TurnFinal, Text: text}, meta)
	var failure finalDeliveryError
	if !errors.As(err, &failure) || failure.sent != 1 || strings.Contains(err.Error(), "fixture-secret") {
		t.Fatalf("delivery error = %v", err)
	}
	got := packets()
	if len(got) != 3 || got[0].Content == got[2].Content || got[1].Content != got[2].Content ||
		got[1].MsgID != "inbound" || got[2].MsgID != "" {
		t.Fatal("provider quota did not switch once, or a delivered packet was resent")
	}
}
