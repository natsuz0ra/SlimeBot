package homeassistant

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"slimebot/internal/platforms"
	"slimebot/internal/platforms/platformtest"
)

func TestStateSubscriptionFiltersCooldownAndNotifications(t *testing.T) {
	sends := make(chan map[string]string, 8)
	stopped := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/websocket" && r.Header.Get("Authorization") != "Bearer mock" {
			t.Error("missing Home Assistant token")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /api/":
			fmt.Fprint(w, `{"message":"API running."}`)
		case "GET /api/websocket":
			defer close(stopped)
			conn := platformtest.Upgrade(t, w, r)
			if conn == nil {
				return
			}
			defer conn.Close()
			var auth map[string]string
			if !platformtest.WriteSocketJSON(t, conn, `{"type":"auth_required"}`) || !platformtest.ReadSocketJSON(t, conn, &auth) {
				return
			}
			if auth["type"] != "auth" || auth["access_token"] != "mock" {
				t.Errorf("unexpected Home Assistant auth: %v", auth)
			}
			var sub map[string]any
			if !platformtest.WriteSocketJSON(t, conn, `{"type":"auth_ok"}`) || !platformtest.ReadSocketJSON(t, conn, &sub) {
				return
			}
			if sub["type"] != "subscribe_events" || sub["event_type"] != "state_changed" || sub["id"] != float64(1) {
				t.Errorf("unexpected subscription: %v", sub)
			}
			if !platformtest.WriteSocketJSON(t, conn, `{"id":1,"type":"result","success":true}`) {
				return
			}
			for _, e := range []struct{ entity, name, from, to string }{
				{"light.kitchen", "Kitchen", "off", "on"},
				{"light.kitchen", "Kitchen", "on", "off"},
				{"switch.excluded", "Excluded", "off", "on"},
				{"sensor.allowed", "Sensor", "same", "same"},
				{"sensor.allowed", "Sensor", "10", "11"},
				{"persistent_notification.slimebot-own", "Own", "off", "on"},
			} {
				event := fmt.Sprintf(`{"id":1,"type":"event","event":{"event_type":"state_changed","context":{"id":%q},"data":{"entity_id":%q,"old_state":{"state":%q},"new_state":{"state":%q,"attributes":{"friendly_name":%q}}}}}`,
					e.entity+e.to, e.entity, e.from, e.to, e.name)
				if !platformtest.WriteSocketJSON(t, conn, event) {
					return
				}
			}
			platformtest.ExpectClosed(t, conn)
		case "POST /api/services/persistent_notification/create", "POST /api/services/notify/mobile_app_phone":
			var msg map[string]string
			if platformtest.JSON(t, r, &msg) {
				msg["path"] = r.URL.Path
				sends <- msg
			}
			fmt.Fprint(w, `[{"context":{"id":"notification-context"}}]`)
		default:
			t.Errorf("unexpected Home Assistant request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, platforms.NewApprovalBroker())}
	rt, err := NewRuntimeAdapter(fmt.Sprintf(`{"url":%q,"token":"mock","domains":"light,persistent_notification","entities":"sensor.allowed"}`, server.URL), deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	platformtest.Probe(t, a)
	platformtest.Start(t, a)
	text := map[string]bool{}
	for range 2 {
		got := platformtest.Await(t, sends)
		if got["path"] != "/api/services/persistent_notification/create" || !strings.HasPrefix(got["notification_id"], notificationPrefix) {
			t.Fatalf("wrong notification: %v", got)
		}
		text[got["message"]] = true
	}
	if !text["reply: Kitchen (light.kitchen): off → on"] || !text["reply: Sensor (sensor.allowed): 10 → 11"] {
		t.Fatalf("wrong state notifications: %v", text)
	}
	platformtest.Stop(t, a)
	platformtest.Await(t, stopped)
	if len(sends) != 0 {
		t.Fatal("filtered or cooled-down event dispatched")
	}
	meta := map[string]string{platforms.ProactiveMetadataKey: "true"}
	if err := a.SendTextWithContext(t.Context(), "notify.mobile_app_phone", "custom", meta); err != nil {
		t.Fatal(err)
	}
	got := platformtest.Await(t, sends)
	if got["path"] != "/api/services/notify/mobile_app_phone" || got["message"] != "custom" {
		t.Fatalf("wrong custom service: %v", got)
	}
	a.cfg.NotifyService = "notify.mobile_app_phone"
	if err := a.SendTextWithContext(t.Context(), "ha_events", "configured", nil); err != nil {
		t.Fatal(err)
	}
	if got := platformtest.Await(t, sends); got["path"] != "/api/services/notify/mobile_app_phone" || got["message"] != "configured" {
		t.Fatalf("wrong configured service: %v", got)
	}
	e := event{EventType: "state_changed"}
	e.Context.ParentID = "notification-context"
	e.Data.EntityID = "light.loop"
	e.Data.NewState = &state{State: "on"}
	if _, ok := a.message(t.Context(), e, time.Now()); ok {
		t.Fatal("reply notification caused a new turn")
	}
}
