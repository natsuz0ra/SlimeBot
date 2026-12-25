package platforms

import (
	"slices"
	"strings"
)

const WeixinDefaultBaseURL = "https://ilinkai.weixin.qq.com"

type PlatformSpec struct {
	ID                string          `json:"id"`
	Name              string          `json:"name"`
	Category          string          `json:"category"`
	Transport         string          `json:"transport"`
	Icon              string          `json:"icon"`
	Description       string          `json:"description"`
	DocsURL           string          `json:"docsUrl"`
	WebhookPath       string          `json:"webhookPath,omitempty"`
	SupportsButtons   bool            `json:"supportsButtons"`
	MaxMessageLen     int             `json:"maxMessageLen"`
	MaxMessageUnit    string          `json:"maxMessageUnit"`
	ProactivePushMode string          `json:"proactivePushMode"`
	Fields            []PlatformField `json:"fields"`
}

type PlatformField struct {
	Key         string                `json:"key"`
	Label       string                `json:"label"`
	Type        string                `json:"type"`
	Required    bool                  `json:"required"`
	Secret      bool                  `json:"secret"`
	Default     any                   `json:"default,omitempty"`
	Placeholder string                `json:"placeholder,omitempty"`
	Help        string                `json:"help,omitempty"`
	Options     []PlatformFieldOption `json:"options,omitempty"`
	Section     string                `json:"section"`
}

type PlatformFieldOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

var accessFields = []PlatformField{
	{Key: "showToolProgress", Label: "显示工具执行进度", Type: "boolean", Default: false, Help: "开启后在消息平台逐条发送工具开始与完成状态；默认仅在需要审批或出错时通知。", Section: "access"},
	{Key: "allowedUsers", Label: "允许的用户", Type: "textarea", Help: "使用逗号或换行分隔用户 ID。填写后严格按白名单放行。", Section: "access"},
	{Key: "commandAdmins", Label: "指令管理员", Type: "textarea", Help: "使用逗号或换行分隔可管理群聊会话的用户 ID。", Section: "access"},
	{Key: "allowedCommands", Label: "群聊成员可执行的指令", Type: "textarea", Help: "使用逗号或换行分隔指令名，例如 model, reasoning。", Section: "access"},
	{Key: "allowAllUsers", Label: "允许所有用户", Type: "boolean", Default: true, Help: "白名单为空时生效。", Section: "access"},
	{Key: "requireMention", Label: "群聊要求提及机器人", Type: "boolean", Default: true, Section: "access"},
	{Key: "freeResponseChats", Label: "无需提及的群聊", Type: "textarea", Help: "使用逗号或换行分隔群聊 ID。", Section: "access"},
	{Key: "homeChannel", Label: "默认会话", Type: "text", Help: "填写机器人主动发送消息的默认会话 ID，也可在要绑定的会话中发送 /home set。", Section: "access"},
}

var platformCatalog = []PlatformSpec{
	platformSpec("feishu", "飞书 / Lark", "china", "websocket", "飞书与 Lark 应用机器人，支持长连接和事件回调。", "https://open.feishu.cn/document/", true, 4000, "runes",
		textField("appId", "App ID", true), secretField("appSecret", "App Secret", true),
		selectField("domain", "开放平台", "feishu", "feishu", "lark"),
		selectField("connectionMode", "连接方式", "websocket", "websocket", "webhook"),
		secretField("encryptKey", "Encrypt Key", false), secretField("verificationToken", "Verification Token", false)),
	platformSpec("dingtalk", "钉钉（DingTalk）", "china", "websocket", "通过 Stream Mode 接收钉钉机器人消息。", "https://open.dingtalk.com/document/", false, 4000, "runes",
		textField("clientId", "Client ID", true), secretField("clientSecret", "Client Secret", true),
		secretField("webhookUrl", "备用 Webhook URL", false)),
	platformSpec("wecom", "企业微信智能机器人", "china", "websocket", "通过长连接收发企业微信智能机器人消息。", "https://developer.work.weixin.qq.com/document/", false, 4000, "runes",
		textField("botId", "Bot ID", true), secretField("secret", "Secret", true),
		defaultField("websocketUrl", "WebSocket URL", "text", "wss://openws.work.weixin.qq.com")),
	platformSpec("wecom_callback", "企业微信（自建应用回调）", "china", "webhook", "通过加密回调接收企业微信自建应用消息。", "https://developer.work.weixin.qq.com/document/", false, 2048, "bytes",
		textField("corpId", "Corp ID", true), secretField("corpSecret", "Corp Secret", true),
		textField("agentId", "Agent ID", true), secretField("token", "Token", true), secretField("encodingAesKey", "Encoding AES Key", true)),
	platformSpec("weixin", "微信（iLink Bot）", "china", "polling", "通过 iLink Bot 接入微信，支持扫码绑定。", "https://ilinkai.weixin.qq.com/", false, 2000, "runes",
		textField("accountId", "账号 ID", true), secretField("token", "Token", true),
		defaultField("baseUrl", "API 地址", "text", WeixinDefaultBaseURL)),
	platformSpec("qqbot", "QQ 机器人", "china", "websocket", "接入 QQ 私聊、群聊与频道机器人。", "https://bot.q.qq.com/wiki/", false, 4000, "runes",
		textField("appId", "App ID", true), secretField("clientSecret", "Client Secret", true), defaultField("sandbox", "沙箱环境", "boolean", false),
		PlatformField{Key: "markdownSupport", Label: "启用原生 Markdown", Type: "boolean", Default: true, Help: "默认开启，需要 QQ 机器人具备 Markdown 消息权限；关闭或被平台拒绝时自动改用纯文本。"},
		PlatformField{Key: "allowProactiveContinuation", Label: "允许主动续发最终答复", Type: "boolean", Default: true, Help: "被动回复过期或额度用完后，向同一私聊或群聊续发最终答复。默认开启。定时推送独立使用主动消息，均受 QQ 权限和频率限制。"}),
	platformSpec("yuanbao", "腾讯元宝", "china", "websocket", "通过元宝开放平台长连接收发消息。", "https://yuanbao.tencent.com/", false, 4000, "runes",
		textField("appId", "App ID", true), secretField("appSecret", "App Secret", true),
		textField("botId", "Bot ID", false), defaultField("apiDomain", "API 地址", "text", "https://bot.yuanbao.tencent.com"),
		urlField("wsUrl", "WebSocket URL", false, ""), textField("routeEnv", "路由环境", false)),

	platformSpec("telegram", "Telegram", "global", "polling", "通过 Bot API 轮询消息，支持附件和审批按钮。", "https://core.telegram.org/bots/api", true, 3500, "utf16",
		PlatformField{Key: "botToken", Label: "Bot Token", Type: "password", Required: true, Secret: true, Placeholder: "123456:ABC…", Help: "通过 @BotFather 获取。"}),
	platformSpec("discord", "Discord", "global", "websocket", "通过 Discord Gateway 接收消息和按钮回调。", "https://discord.com/developers/docs/intro", true, 2000, "utf16",
		secretField("botToken", "Bot Token", true)),
	platformSpec("slack", "Slack", "global", "websocket", "通过 Slack Socket Mode 接收工作区消息。", "https://api.slack.com/apis/socket-mode", true, 3800, "runes",
		PlatformField{Key: "botToken", Label: "Bot Token", Type: "password", Required: true, Secret: true, Placeholder: "xoxb-…"},
		PlatformField{Key: "appToken", Label: "App Token", Type: "password", Required: true, Secret: true, Placeholder: "xapp-…", Help: "在 Slack 应用的 Slash Commands 中配置 /slimebot，可用 /slimebot help 查看指令。"}),
	platformSpec("whatsapp_cloud", "WhatsApp Business (Cloud)", "global", "webhook", "接入 Meta Cloud API 消息和交互按钮。", "https://developers.facebook.com/docs/whatsapp/cloud-api/", true, 4000, "runes",
		textField("phoneNumberId", "Phone Number ID", true), secretField("accessToken", "Access Token", true),
		PlatformField{Key: "appSecret", Label: "App Secret", Type: "password", Secret: true, Help: "接收入站 Webhook 时必填，用于校验事件签名。"},
		PlatformField{Key: "verifyToken", Label: "Verify Token", Type: "password", Secret: true, Help: "用于验证 Webhook 握手。"},
		defaultField("apiVersion", "Graph API 版本", "text", "v20.0"), textField("wabaId", "WhatsApp Business Account ID", false)),
	platformSpec("whatsapp", "WhatsApp (Bridge)", "global", "polling", "通过自托管 HTTP Bridge 接入 WhatsApp。", "https://baileys.wiki/", false, 4000, "runes",
		urlField("bridgeUrl", "Bridge URL", true, "http://127.0.0.1:3001"),
		PlatformField{Key: "bridgeToken", Label: "Bridge Token", Type: "password", Secret: true, Help: "接收入站 Webhook 时必填。"},
		defaultField("pollIntervalSec", "轮询间隔（秒）", "number", 5)),
	platformSpec("teams", "Microsoft Teams", "global", "webhook", "通过 Microsoft Bot Framework 接入 Teams 消息。", "https://learn.microsoft.com/microsoftteams/platform/bots/what-are-bots", false, 4000, "runes",
		textField("appId", "App ID", true), secretField("appPassword", "App Password", true),
		defaultField("tenantId", "Tenant ID", "text", "botframework.com")),
	platformSpec("line", "LINE", "global", "webhook", "通过 LINE Messaging API 收发消息、附件和审批按钮。", "https://developers.line.biz/en/docs/messaging-api/", true, 4500, "utf16",
		secretField("channelAccessToken", "Channel Access Token", true), secretField("channelSecret", "Channel Secret", true)),
	platformSpec("google_chat", "Google Chat", "global", "webhook", "通过服务账号接入 Google Chat 会话。", "https://developers.google.com/workspace/chat", false, 4000, "runes",
		PlatformField{Key: "serviceAccountJson", Label: "服务账号 JSON", Type: "textarea", Required: true, Secret: true, Help: "粘贴 Google Cloud 服务账号的 JSON 密钥。"},
		PlatformField{Key: "verificationToken", Label: "Verification Token", Type: "password", Secret: true, Help: "接收入站 Webhook 时必填。"},
		textField("projectNumber", "项目编号", false)),

	platformSpec("mattermost", "Mattermost", "selfhosted", "websocket", "连接自托管 Mattermost 服务，支持线程回复。", "https://developers.mattermost.com/integrate/reference/bot-accounts/", false, 4000, "runes",
		urlField("serverUrl", "服务器地址", true, ""), secretField("token", "Token", true), selectField("replyMode", "回复模式", "off", "off", "thread")),
	platformSpec("matrix", "Matrix", "selfhosted", "polling", "通过 Matrix Client-Server API 同步房间消息。", "https://spec.matrix.org/latest/client-server-api/", false, 4000, "runes",
		urlField("homeserver", "Homeserver", true, ""),
		PlatformField{Key: "accessToken", Label: "Access Token", Type: "password", Secret: true, Help: "可改用用户 ID 和密码登录。"},
		textField("userId", "用户 ID", false), secretField("password", "密码", false)),
	platformSpec("signal", "Signal (signal-cli)", "selfhosted", "sse", "通过 signal-cli 接收事件并回复 Signal 消息。", "https://github.com/AsamK/signal-cli", false, 4000, "runes",
		urlField("httpUrl", "HTTP 地址", true, "http://127.0.0.1:8080"),
		PlatformField{Key: "account", Label: "账号", Type: "text", Required: true, Help: "使用 E.164 格式的手机号码。"}),
	platformSpec("bluebubbles", "BlueBubbles (iMessage)", "selfhosted", "webhook", "通过 BlueBubbles 接入 iMessage。", "https://docs.bluebubbles.app/", false, 4000, "runes",
		urlField("serverUrl", "服务器地址", true, ""), secretField("password", "密码", true)),
	platformSpec("email", "Email (IMAP/SMTP)", "selfhosted", "polling", "轮询 IMAP 未读邮件，通过 SMTP 回复。", "https://www.rfc-editor.org/rfc/rfc9051", false, 16000, "runes",
		textField("address", "邮箱地址", true), secretField("password", "邮箱密码", true),
		textField("imapHost", "IMAP 主机", true), textField("smtpHost", "SMTP 主机", true),
		defaultField("imapPort", "IMAP 端口", "number", 993), defaultField("smtpPort", "SMTP 端口", "number", 587),
		defaultField("pollIntervalSec", "轮询间隔（秒）", "number", 30)),
	platformSpec("sms", "SMS (Twilio)", "selfhosted", "webhook", "通过 Twilio Programmable Messaging 收发短信。", "https://www.twilio.com/docs/messaging", false, 1500, "runes",
		textField("accountSid", "Account SID", true), secretField("authToken", "Auth Token", true), textField("fromNumber", "发送号码", true),
		PlatformField{Key: "webhookUrl", Label: "外部 Webhook URL", Type: "text", Help: "填写 Twilio 实际请求的完整 URL，用于验签。"}),
	platformSpec("irc", "IRC", "selfhosted", "socket", "通过 TCP 或 TLS 接入 IRC 私聊与频道。", "https://modern.ircdocs.horse/", false, 400, "bytes",
		textField("server", "服务器", true), textField("nick", "昵称", true), defaultField("port", "端口", "number", 6697),
		defaultField("useTls", "使用 TLS", "boolean", true), secretField("password", "服务器密码", false),
		textField("saslUsername", "SASL 用户名", false), secretField("saslPassword", "SASL 密码", false),
		PlatformField{Key: "channels", Label: "频道", Type: "textarea", Help: "使用逗号或换行分隔频道名。"}),
	platformSpec("ntfy", "ntfy", "selfhosted", "sse", "订阅 ntfy 主题并发布回复。", "https://docs.ntfy.sh/", false, 3500, "bytes",
		textField("topic", "订阅主题", true), defaultField("serverUrl", "服务器地址", "text", "https://ntfy.sh"),
		secretField("token", "Access Token", false), textField("username", "用户名", false), secretField("password", "密码", false),
		textField("replyTopic", "回复主题", false), defaultField("markdown", "启用 Markdown", "boolean", true)),
	platformSpec("simplex", "SimpleX Chat", "selfhosted", "websocket", "连接 SimpleX Chat CLI 的 WebSocket 服务。", "https://simplex.chat/docs/cli.html", false, 4000, "runes",
		defaultField("wsUrl", "WebSocket URL", "text", "ws://127.0.0.1:5225"),
		defaultField("autoAccept", "自动接受邀请", "boolean", true)),
	platformSpec("homeassistant", "Home Assistant", "selfhosted", "websocket", "按实体或域监听 Home Assistant 事件并发送通知。", "https://developers.home-assistant.io/docs/api/websocket/", false, 4000, "runes",
		urlField("url", "服务器地址", true, "http://homeassistant.local:8123"), secretField("token", "长期访问令牌", true),
		PlatformField{Key: "entities", Label: "实体过滤", Type: "textarea", Help: "使用逗号或换行分隔实体 ID。"},
		PlatformField{Key: "domains", Label: "域过滤", Type: "textarea", Help: "使用逗号或换行分隔域名。"},
		defaultField("cooldownSec", "冷却时间（秒）", "number", 60), textField("notifyService", "通知服务", false)),
	platformSpec("webhook", "通用 Webhook", "selfhosted", "webhook", "接收签名或 Bearer 认证的 JSON 事件，可回调处理结果。", "https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries", false, 16000, "runes",
		secretField("secret", "签名密钥", true), defaultField("signatureHeader", "签名请求头", "text", "X-SlimeBot-Signature"),
		secretField("callbackUrl", "回复回调 URL", false), secretField("callbackAuthHeader", "回调 Authorization 请求头", false)),
}

func platformSpec(id, name, category, transport, description, docsURL string, buttons bool, limit int, unit string, fields ...PlatformField) PlatformSpec {
	for i := range fields {
		fields[i].Section = "credentials"
	}
	spec := PlatformSpec{ID: id, Name: name, Category: category, Transport: transport, Icon: "/im_icon/" + id + ".svg", Description: description,
		DocsURL: docsURL, SupportsButtons: buttons, MaxMessageLen: limit, MaxMessageUnit: unit, Fields: append(fields, accessFields...)}
	switch id {
	case "dingtalk", "webhook":
		spec.ProactivePushMode = "webhook_fallback"
	case "weixin", "wecom", "yuanbao", "teams", "whatsapp_cloud":
		spec.ProactivePushMode = "context_required"
	default:
		spec.ProactivePushMode = "native"
	}
	if transport == "webhook" || id == "feishu" || id == "whatsapp" {
		spec.WebhookPath = "/api/webhooks/platforms/" + id
	}
	return spec
}

func textField(key, label string, required bool) PlatformField {
	return PlatformField{Key: key, Label: label, Type: "text", Required: required}
}

func secretField(key, label string, required bool) PlatformField {
	return PlatformField{Key: key, Label: label, Type: "password", Required: required, Secret: true}
}

func urlField(key, label string, required bool, placeholder string) PlatformField {
	return PlatformField{Key: key, Label: label, Type: "text", Required: required, Placeholder: placeholder}
}

func defaultField(key, label, typ string, value any) PlatformField {
	return PlatformField{Key: key, Label: label, Type: typ, Default: value}
}

func selectField(key, label, value string, options ...string) PlatformField {
	field := defaultField(key, label, "select", value)
	for _, option := range options {
		field.Options = append(field.Options, PlatformFieldOption{Value: option, Label: option})
	}
	return field
}

func (spec PlatformSpec) clone() PlatformSpec {
	spec.Fields = slices.Clone(spec.Fields)
	for i := range spec.Fields {
		spec.Fields[i].Options = slices.Clone(spec.Fields[i].Options)
	}
	return spec
}

func Catalog() []PlatformSpec {
	specs := make([]PlatformSpec, len(platformCatalog))
	for i, spec := range platformCatalog {
		specs[i] = spec.clone()
	}
	return specs
}

func findPlatformSpec(id string) (PlatformSpec, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, spec := range platformCatalog {
		if spec.ID == id {
			return spec, true
		}
	}
	return PlatformSpec{}, false
}

func LookupPlatformSpec(id string) (PlatformSpec, bool) {
	spec, ok := findPlatformSpec(id)
	return spec.clone(), ok
}

func IsKnownPlatform(id string) bool {
	_, ok := findPlatformSpec(id)
	return ok
}
