package platforms

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestCatalogPlatformCoverage(t *testing.T) {
	want := map[string][]string{
		"china":      {"feishu", "dingtalk", "wecom", "wecom_callback", "weixin", "qqbot", "yuanbao"},
		"global":     {"telegram", "discord", "slack", "whatsapp_cloud", "whatsapp", "teams", "line", "google_chat"},
		"selfhosted": {"mattermost", "matrix", "signal", "bluebubbles", "email", "sms", "irc", "ntfy", "simplex", "homeassistant", "webhook"},
	}
	webhooks := []string{"feishu", "wecom_callback", "whatsapp_cloud", "whatsapp", "teams", "line", "google_chat", "bluebubbles", "sms", "webhook"}
	buttons := []string{"feishu", "telegram", "discord", "slack", "whatsapp_cloud", "line"}
	limits := map[string]int{"wecom_callback": 2048, "weixin": 2000, "qqbot": 4000, "telegram": 3500, "discord": 2000, "slack": 3800,
		"line": 4500, "email": 16000, "sms": 1500, "irc": 400, "ntfy": 3500, "webhook": 16000}
	got := make(map[string][]string)
	for _, spec := range Catalog() {
		got[spec.Category] = append(got[spec.Category], spec.ID)
		if spec.Name == "" || spec.Description == "" || !strings.HasPrefix(spec.DocsURL, "https://") || spec.Icon != "/im_icon/"+spec.ID+".svg" {
			t.Errorf("incomplete %s metadata: %+v", spec.ID, spec)
		}
		if IsKnownPlatform(" "+strings.ToUpper(spec.ID)+" ") == false {
			t.Errorf("missing lookup for %q", spec.ID)
		}
		path := ""
		if slices.Contains(webhooks, spec.ID) {
			path = "/api/webhooks/platforms/" + spec.ID
		}
		limit, unit := limits[spec.ID], "runes"
		if limit == 0 {
			limit = 4000
		}
		switch spec.ID {
		case "telegram", "discord", "line":
			unit = "utf16"
		case "irc", "wecom_callback", "ntfy":
			unit = "bytes"
		}
		if spec.WebhookPath != path || spec.SupportsButtons != slices.Contains(buttons, spec.ID) ||
			spec.MaxMessageLen != limit || spec.MaxMessageUnit != unit {
			t.Errorf("incorrect webhook, button, or length metadata for %s", spec.ID)
		}
		fields := make(map[string]bool)
		for _, field := range spec.Fields {
			if fields[field.Key] || field.Key == "" || field.Label == "" || field.Type == "" ||
				(field.Section != "access" && field.Section != "credentials") {
				t.Errorf("invalid %s field %+v", spec.ID, field)
			}
			fields[field.Key] = true
		}
		for _, key := range []string{"allowedUsers", "allowAllUsers", "requireMention", "freeResponseChats", "homeChannel"} {
			if !fields[key] {
				t.Errorf("%s lacks %s", spec.ID, key)
			}
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("catalog platforms = %v, want %v", got, want)
	}
	if IsKnownPlatform("custom") {
		t.Fatal("custom should not be part of the catalog")
	}
}

func TestCatalogResultsAreIndependent(t *testing.T) {
	spec, _ := LookupPlatformSpec("feishu")
	spec.Fields[0].Key = "modified"
	spec.Fields[2].Options[0].Value = "modified"
	fresh := Catalog()[0]
	if fresh.Fields[0].Key != "appId" || fresh.Fields[2].Options[0].Value != "feishu" {
		t.Fatalf("lookup modified metadata: %+v", fresh.Fields)
	}
}
