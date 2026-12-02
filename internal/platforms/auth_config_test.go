package platforms

import (
	"reflect"
	"testing"
)

func TestParseTelegramBotToken(t *testing.T) {
	got := ParseTelegramBotToken(`{"botToken":"  abc123  "}`)
	if got != "abc123" {
		t.Fatalf("expected trimmed token, got %q", got)
	}
}

func TestParseTelegramBotToken_InvalidJSON(t *testing.T) {
	if got := ParseTelegramBotToken("{"); got != "" {
		t.Fatalf("expected empty token for invalid json, got %q", got)
	}
}

func TestValidateAuthConfig_TelegramRequiresToken(t *testing.T) {
	err := ValidateAuthConfig("telegram", `{"botToken":"   "}`)
	if err == nil {
		t.Fatal("expected telegram config validation error")
	}
}

func TestValidateAuthConfig_NonTelegramOnlyChecksJSON(t *testing.T) {
	if err := ValidateAuthConfig("custom", `{"anything":1}`); err != nil {
		t.Fatalf("unexpected validation error: %v", err)
	}
}

func TestValidateAuthConfigCatalogFields(t *testing.T) {
	for _, test := range []struct {
		platform, raw string
		valid         bool
	}{
		{"telegram", `{"botToken":42}`, false},
		{"telegram", `{"BotToken":"legacy"}`, true},
		{"telegram", `{"botToken":"abc","allowAllUsers":" "}`, false},
		{"feishu", `{"appId":"id","appSecret":"secret","connectionMode":"http"}`, false},
		{"slack", `{"botToken":"token"}`, false},
		{"email", `{"address":"test@example.org","password":"password","imapHost":"imap","smtpHost":"smtp","imapPort":993}`, true},
		{"matrix", `{"homeserver":"https://example.org","accessToken":"abc"}`, true},
		{"matrix", `{"homeserver":"https://example.org","userId":"alice","password":"abc"}`, true},
		{"matrix", `{"homeserver":"https://example.org","password":"abc"}`, false},
		{"qqbot", `{"appId":"abc","clientSecret":"abc","sandbox":false}`, true},
		{"custom", `null`, false},
		{"custom", `[]`, false},
		{"custom", `{} {}`, false},
	} {
		if err := ValidateAuthConfig(test.platform, test.raw); (err == nil) != test.valid {
			t.Errorf("%s validation valid=%v, want %v: %v", test.platform, err == nil, test.valid, err)
		}
	}
}

func TestAuthConfigSecretSanitizationAndMerge(t *testing.T) {
	raw := `{"appId":"id","appSecret":"stored","encryptKey":"old","verificationToken":"keep","allowedUsers":"42","formerCredential":"unknown"}`
	sanitized, configured := SanitizeAuthConfig("feishu", raw)
	if sanitized != `{"allowedUsers":"42","appId":"id","appSecret":"","encryptKey":"","verificationToken":""}` ||
		!reflect.DeepEqual(configured, []string{"appSecret", "encryptKey", "verificationToken"}) {
		t.Fatalf("sanitized config = %s, configured secrets = %v", sanitized, configured)
	}
	merged, err := MergeAuthConfigSecrets("feishu", raw,
		`{"appId":"edited","appSecret":" ","encryptKey":"new","allowedUsers":"43"}`, []string{"verificationToken"})
	if err != nil || merged != `{"allowedUsers":"43","appId":"edited","appSecret":"stored","encryptKey":"new","verificationToken":""}` {
		t.Fatalf("merged config = %s, err = %v", merged, err)
	}
	if _, err := MergeAuthConfigSecrets("feishu", raw, `{}`, []string{"appId"}); err == nil {
		t.Fatal("clearSecrets accepted a non-secret field")
	}
	if got, secrets := SanitizeAuthConfig("custom", `{"unknown":"hidden","botToken":{"raw":"value"}}`); got != "{}" || len(secrets) > 0 {
		t.Fatalf("unknown platform response contains unclassified values: %s, %v", got, secrets)
	}
	if got, secrets := SanitizeAuthConfig("telegram", `{"BotToken":"legacy"}`); got != `{"botToken":""}` || !reflect.DeepEqual(secrets, []string{"botToken"}) {
		t.Fatalf("legacy Telegram config = %s, %v", got, secrets)
	}
}
