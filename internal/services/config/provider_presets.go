package config

import "slices"

type ProviderPreset struct {
	ID                  string                 `json:"id"`
	Name                string                 `json:"name"`
	Icon                string                 `json:"icon"`
	Kind                string                 `json:"kind"`
	Protocol            string                 `json:"protocol"`
	Endpoints           map[string]string      `json:"endpoints"`
	Note                string                 `json:"note,omitempty"`
	Website             string                 `json:"website,omitempty"`
	KeysURL             string                 `json:"keysUrl,omitempty"`
	RegionLabel         string                 `json:"regionLabel,omitempty"`
	Regions             []ProviderPresetRegion `json:"regions,omitempty"`
	NoList              bool                   `json:"noList,omitempty"`
	NoKey               bool                   `json:"noKey,omitempty"`
	KeyHint             string                 `json:"keyHint,omitempty"`
	EndpointPlaceholder string                 `json:"endpointPlaceholder,omitempty"`
	EndpointHint        string                 `json:"endpointHint,omitempty"`
	ModelPrefix         string                 `json:"modelPrefix,omitempty"`
	DefaultModels       []string               `json:"defaultModels,omitempty"`
	HeaderHints         []string               `json:"headerHints,omitempty"`
}

type ProviderPresetRegion struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Endpoints     map[string]string `json:"endpoints"`
	Website       string            `json:"website,omitempty"`
	KeysURL       string            `json:"keysUrl,omitempty"`
	Lists         bool              `json:"lists,omitempty"`
	DefaultModels []string          `json:"defaultModels,omitempty"`
}

type ProviderPresetCatalog struct {
	Presets   []ProviderPreset `json:"presets"`
	MoreIcons []string         `json:"moreIcons"`
}

func ListProviderPresets() ProviderPresetCatalog {
	return ProviderPresetCatalog{Presets: providerPresets, MoreIcons: moreProviderIcons}
}

func providerPreset(id string) ProviderPreset {
	if i := slices.IndexFunc(providerPresets, func(p ProviderPreset) bool { return p.ID == id }); i >= 0 {
		return providerPresets[i]
	}
	return ProviderPreset{}
}

// ProviderPresetAllowsNoAPIKey reports whether a preset accepts an empty key.
func ProviderPresetAllowsNoAPIKey(id string) bool {
	return providerPreset(id).NoKey
}

func (p ProviderPreset) region(id, protocol, baseURL string) ProviderPresetRegion {
	if id == "" && len(p.Regions) > 0 {
		if i := slices.IndexFunc(p.Regions, func(r ProviderPresetRegion) bool {
			return r.Endpoints[protocol] != "" && r.Endpoints[protocol] == baseURL
		}); i >= 0 {
			return p.Regions[i]
		}
		return p.Regions[0]
	}
	if i := slices.IndexFunc(p.Regions, func(r ProviderPresetRegion) bool { return r.ID == id }); i >= 0 {
		return p.Regions[i]
	}
	return ProviderPresetRegion{}
}

var arkPlanModels = []string{
	"ark-code-latest", "doubao-seed-2.2-turbo", "coze-2.2-turbo", "kimi-k3.2-flash",
	"doubao-seed-evolving", "doubao-seed-2.1-pro", "doubao-seed-2.1-lite",
	"doubao-seed-2.0-mini", "glm-5.4", "glm-5.3-flash", "glm-5.3", "deepseek-v4.1-flash-1214",
	"deepseek-v4.1-flash-economy", "deepseek-v4-flash", "deepseek-v4-pro",
	"kimi-k3.1-pro", "kimi-k2.8-preview",
}
var arkAgentPlanModels = []string{
	"ark-code-latest", "doubao-seed-2.0-mini", "doubao-seed-2.1-lite", "deepseek-v4-flash", "glm-5.3-flash",
	"doubao-seed-2.2-turbo", "coze-2.2-turbo", "kimi-k3.2-flash",
	"doubao-seed-2.1-pro", "doubao-seed-evolving", "minimax-m4", "glm-5.4", "glm-5.3", "kimi-k2.8-preview",
	"deepseek-v4-pro", "kimi-k3.1-pro", "deepseek-v4.1-flash-1214", "deepseek-v4.1-flash-economy",
}
var alibabaPlanModels = []string{
	"auto", "qwen4-max", "qwen4-max-preview", "qwen3.8-max", "qwen3.8-flash", "qwen3.7-max", "qwen3.7-plus", "qwen3.6-flash",
	"deepseek-v4.1-flash", "deepseek-v4.1-flash-1017", "deepseek-v4-pro", "deepseek-v4-pro-0813", "deepseek-v4-flash-0731",
	"glm-5.4", "glm-5.3", "glm-5.2",
}

// Ordered as displayed in the provider picker.
var providerPresets = []ProviderPreset{
	{ID: "anthropic", Name: "Anthropic", Icon: "claude-color", Kind: "vendor", Protocol: "anthropic",
		Endpoints:   map[string]string{"anthropic": "https://api.anthropic.com"},
		Website:     "https://console.anthropic.com",
		KeysURL:     "https://console.anthropic.com/settings/keys",
		HeaderHints: []string{"anthropic-workspace-id"},
	},
	{ID: "openai", Name: "OpenAI", Icon: "openai", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.openai.com/v1"},
		Website:   "https://platform.openai.com",
		KeysURL:   "https://platform.openai.com/api-keys",
	},
	{ID: "google", Name: "Google Gemini", Icon: "gemini-color", Kind: "vendor", Protocol: "gemini",
		Endpoints: map[string]string{
			"openai": "https://generativelanguage.googleapis.com/v1beta/openai",
			"gemini": "https://generativelanguage.googleapis.com/v1beta",
		},
		Website: "https://aistudio.google.com",
		KeysURL: "https://aistudio.google.com/apikey",
		Note:    "Gemini Developer API",
	},
	{ID: "google-vertex", Name: "Google Vertex AI", Icon: "vertexai-color", Kind: "vendor", Protocol: "gemini",
		Endpoints: map[string]string{"gemini": "https://aiplatform.googleapis.com/v1/publishers/google"},
		Website:   "https://docs.cloud.google.com/gemini-enterprise-agent-platform/models",
		KeysURL:   "https://console.cloud.google.com/vertex-ai/studio",
		DefaultModels: []string{
			"gemini-3.8-flash", "gemini-3.7-flash", "gemini-3.6-flash", "gemini-3.5-flash", "gemini-3.5-flash-lite",
			"gemini-4-neon", "gemini-4-carbon", "gemini-4-hydrogen", "gemini-4-argon", "gemini-3.1-pro-preview",
			"gemini-3.1-pro-preview-customtools", "gemini-3.1-flash-lite", "gemini-3-flash-preview", "gemini-2.5-pro",
			"gemini-2.5-flash", "gemini-2.5-flash-lite",
		},
		Note:                "Gemini · Vertex AI Express",
		EndpointPlaceholder: "https://aiplatform.googleapis.com/v1/publishers/google",
		EndpointHint:        "Use a Vertex AI Express API key or your Gemini-compatible proxy URL.",
		NoList:              true,
		HeaderHints:         []string{"X-Vertex-AI-LLM-Request-Type", "X-Vertex-AI-LLM-Shared-Request-Type"},
	},
	{ID: "deepseek", Name: "DeepSeek", Icon: "deepseek-color", Kind: "vendor", Protocol: "deepseek",
		Endpoints: map[string]string{"anthropic": "https://api.deepseek.com/anthropic", "deepseek": "https://api.deepseek.com/v1"},
		Website:   "https://platform.deepseek.com",
		KeysURL:   "https://platform.deepseek.com/api_keys",
	},
	{ID: "xai", Name: "xAI", Icon: "xai", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.x.ai/v1", "anthropic": "https://api.x.ai"},
		Website:   "https://console.x.ai",
		KeysURL:   "https://console.x.ai",
	},
	{ID: "meta", Name: "Meta Model API", Icon: "meta-color", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.meta.ai/v1"},
		Website:   "https://dev.meta.ai/docs",
		KeysURL:   "https://dev.meta.ai",
		Note:      "Muse models · pay as you go",
	},
	{ID: "moonshot", Name: "Kimi", Icon: "kimi", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.moonshot.ai/v1", "anthropic": "https://api.moonshot.ai/anthropic"},
		Website:   "https://platform.kimi.ai",
		KeysURL:   "https://platform.kimi.ai/console/api-keys",
	},
	{ID: "moonshot-cn", Name: "Kimi (China)", Icon: "kimi", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.moonshot.cn/v1", "anthropic": "https://api.moonshot.cn/anthropic"},
		Website:   "https://platform.kimi.com",
		KeysURL:   "https://platform.kimi.com/console/api-keys",
	},
	{ID: "kimi-code", Name: "Kimi Code", Icon: "kimi", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.kimi.ai/coding/v1", "anthropic": "https://api.kimi.ai/coding"},
		Website:   "https://www.kimi.ai/code",
		KeysURL:   "https://www.kimi.ai/code/console",
		Note:      "Membership",
	},
	{ID: "kimi-code-cn", Name: "Kimi Code (China)", Icon: "kimi", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.kimi.com/coding/v1", "anthropic": "https://api.kimi.com/coding"},
		Website:   "https://www.kimi.com/code",
		KeysURL:   "https://www.kimi.com/code/console",
		Note:      "Membership",
	},
	{ID: "zhipu", Name: "Zhipu GLM", Icon: "zhipu-color", Kind: "vendor", Protocol: "openai",
		Endpoints:   map[string]string{"openai": "https://open.bigmodel.cn/api/paas/v4", "anthropic": "https://open.bigmodel.cn/api/anthropic"},
		Website:     "https://open.bigmodel.cn",
		KeysURL:     "https://open.bigmodel.cn/usercenter/proj-mgmt/apikeys",
		RegionLabel: "Plan",
		Regions: []ProviderPresetRegion{
			{ID: "api", Name: "Pay as you go",
				Endpoints: map[string]string{"openai": "https://open.bigmodel.cn/api/paas/v4", "anthropic": "https://open.bigmodel.cn/api/anthropic"},
			},
			{ID: "coding", Name: "Coding Plan",
				Endpoints: map[string]string{
					"openai":    "https://open.bigmodel.cn/api/coding/paas/v4",
					"anthropic": "https://open.bigmodel.cn/api/anthropic",
				},
			},
		},
	},
	{ID: "zai", Name: "Z.ai", Icon: "zai", Kind: "vendor", Protocol: "openai",
		Endpoints:   map[string]string{"openai": "https://api.z.ai/api/paas/v4", "anthropic": "https://api.z.ai/api/anthropic"},
		Website:     "https://z.ai",
		KeysURL:     "https://z.ai/manage-apikey/apikey-list",
		RegionLabel: "Plan",
		Regions: []ProviderPresetRegion{
			{ID: "api", Name: "Pay as you go",
				Endpoints: map[string]string{"openai": "https://api.z.ai/api/paas/v4", "anthropic": "https://api.z.ai/api/anthropic"},
			},
			{ID: "coding", Name: "Coding Plan",
				Endpoints: map[string]string{"openai": "https://api.z.ai/api/coding/paas/v4", "anthropic": "https://api.z.ai/api/anthropic"},
			},
		},
	},
	{ID: "minimax", Name: "MiniMax", Icon: "minimax-color", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.minimax.io/v1", "anthropic": "https://api.minimax.io/anthropic"},
		Website:   "https://platform.minimax.io",
		KeysURL:   "https://platform.minimax.io/user-center/basic-information/interface-key",
	},
	{ID: "minimax-cn", Name: "MiniMax (China)", Icon: "minimax-color", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.minimaxi.com/v1", "anthropic": "https://api.minimaxi.com/anthropic"},
		Website:   "https://platform.minimaxi.com",
		KeysURL:   "https://platform.minimaxi.com/user-center/basic-information/interface-key",
	},
	{ID: "stepfun", Name: "StepFun", Icon: "stepfun", Kind: "vendor", Protocol: "openai",
		Endpoints:   map[string]string{"openai": "https://api.stepfun.ai/step_plan/v1", "anthropic": "https://api.stepfun.ai/step_plan"},
		Website:     "https://platform.stepfun.ai",
		KeysURL:     "https://platform.stepfun.ai/interface-key",
		RegionLabel: "Plan",
		Regions: []ProviderPresetRegion{
			{ID: "plan", Name: "Step Plan",
				Endpoints: map[string]string{"openai": "https://api.stepfun.ai/step_plan/v1", "anthropic": "https://api.stepfun.ai/step_plan"},
			},
			{ID: "api", Name: "Pay as you go",
				Endpoints: map[string]string{"openai": "https://api.stepfun.ai/v1", "anthropic": "https://api.stepfun.ai"},
			},
		},
	},
	{ID: "stepfun-cn", Name: "StepFun (China)", Icon: "stepfun", Kind: "vendor", Protocol: "openai",
		Endpoints:   map[string]string{"openai": "https://api.stepfun.com/step_plan/v1", "anthropic": "https://api.stepfun.com/step_plan"},
		Website:     "https://platform.stepfun.com",
		KeysURL:     "https://platform.stepfun.com/interface-key",
		RegionLabel: "Plan",
		Regions: []ProviderPresetRegion{
			{ID: "plan", Name: "Step Plan",
				Endpoints: map[string]string{"openai": "https://api.stepfun.com/step_plan/v1", "anthropic": "https://api.stepfun.com/step_plan"},
			},
			{ID: "api", Name: "Pay as you go",
				Endpoints: map[string]string{"openai": "https://api.stepfun.com/v1", "anthropic": "https://api.stepfun.com"},
			},
		},
	},
	{ID: "xiaomi", Name: "Xiaomi MiMo", Icon: "mimocode", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{
			"openai":    "https://token-plan-cn.xiaomimimo.com/v1",
			"anthropic": "https://token-plan-cn.xiaomimimo.com/anthropic",
		},
		Website: "https://platform.xiaomimimo.com",
		KeysURL: "https://platform.xiaomimimo.com/token-plan",
		Note:    "Token Plan · pay as you go",
		Regions: []ProviderPresetRegion{
			{ID: "plan-cn", Name: "Plan · China",
				Endpoints: map[string]string{
					"openai":    "https://token-plan-cn.xiaomimimo.com/v1",
					"anthropic": "https://token-plan-cn.xiaomimimo.com/anthropic",
				},
			},
			{ID: "plan-sgp", Name: "Plan · Singapore",
				Endpoints: map[string]string{
					"openai":    "https://token-plan-sgp.xiaomimimo.com/v1",
					"anthropic": "https://token-plan-sgp.xiaomimimo.com/anthropic",
				},
			},
			{ID: "plan-ams", Name: "Plan · Europe",
				Endpoints: map[string]string{
					"openai":    "https://token-plan-ams.xiaomimimo.com/v1",
					"anthropic": "https://token-plan-ams.xiaomimimo.com/anthropic",
				},
			},
			{ID: "api", Name: "Pay as you go",
				Endpoints: map[string]string{"openai": "https://api.xiaomimimo.com/v1", "anthropic": "https://api.xiaomimimo.com/anthropic"},
			},
		},
	},
	{ID: "longcat", Name: "LongCat", Icon: "longcat", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.longcat.chat/openai/v1", "anthropic": "https://api.longcat.chat/anthropic"},
		Website:   "https://longcat.chat/platform/docs/zh/api-docs",
		KeysURL:   "https://longcat.chat/platform/api_keys",
	},
	{ID: "teleai", Name: "TeleAI", Icon: "teleai-color", Kind: "vendor", Protocol: "openai",
		Endpoints:     map[string]string{"openai": "https://api-maas.teleai.com.cn/v1", "anthropic": "https://api-maas.teleai.com.cn"},
		Website:       "https://www.teleai.com.cn/docOverview",
		KeysURL:       "https://console.teleai.com.cn/model-service-web/system-management/api-key",
		DefaultModels: []string{"Xing4.0-29B-A4B", "TeleChat3-438B-A24B", "Xing4.1-Preview"},
		Note:          "星辰MaaS · 中国电信",
		NoList:        true,
	},
	{ID: "baidu-qianfan", Name: "Baidu Qianfan", Icon: "baiducloud-color", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{
			"openai":    "https://qianfan.baidubce.com/v2/tokenplan/personal",
			"anthropic": "https://qianfan.baidubce.com/anthropic/tokenplan/personal",
		},
		Website: "https://cloud.baidu.com/doc/qianfan/s/Dmrabu8b6",
		KeysURL: "https://console.bce.baidu.com/qianfan/resource/token-plan",
		DefaultModels: []string{
			"qianfan-code-latest", "deepseek-v4.1-flash", "deepseek-v4-pro", "deepseek-v4-pro-0813",
			"deepseek-v4-flash", "deepseek-v4-flash-0731", "deepseek-v3.2", "glm-5.3", "glm-5.3-flash", "glm-5.2",
			"glm-5.1", "glm-5",
		},
		Note:        "Token Plan · pay as you go",
		NoList:      true,
		RegionLabel: "Plan",
		Regions: []ProviderPresetRegion{
			{ID: "personal", Name: "Token Plan Personal",
				Endpoints: map[string]string{
					"openai":    "https://qianfan.baidubce.com/v2/tokenplan/personal",
					"anthropic": "https://qianfan.baidubce.com/anthropic/tokenplan/personal",
				},
			},
			{ID: "team", Name: "Token Plan Enterprise",
				Endpoints: map[string]string{
					"openai":    "https://qianfan.baidubce.com/v2/tokenplan/team",
					"anthropic": "https://qianfan.baidubce.com/anthropic/tokenplan/team",
				},
			},
			{ID: "api", Name: "Pay as you go",
				Endpoints: map[string]string{"openai": "https://qianfan.baidubce.com/v2", "anthropic": "https://qianfan.baidubce.com/anthropic"},
				KeysURL:   "https://console.bce.baidu.com/iam/#/iam/apikey/list",
				Lists:     true,
			},
		},
	},
	{ID: "tencent-cloud", Name: "Tencent Cloud", Icon: "tencentcloud-color", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{
			"openai":    "https://tokenhub.tencentmaas.com/plan/v3",
			"anthropic": "https://tokenhub.tencentmaas.com/plan/anthropic",
		},
		Website: "https://cloud.tencent.com/document/product/1823/130060",
		KeysURL: "https://console.cloud.tencent.com/tokenhub/tokenplan",
		Note:    "Token Plan · pay as you go",
		Regions: []ProviderPresetRegion{
			{ID: "plan", Name: "Plan · China",
				Endpoints: map[string]string{
					"openai":    "https://tokenhub.tencentmaas.com/plan/v3",
					"anthropic": "https://tokenhub.tencentmaas.com/plan/anthropic",
				},
				Website: "https://cloud.tencent.com/document/product/1823/130060",
				KeysURL: "https://console.cloud.tencent.com/tokenhub/tokenplan",
				DefaultModels: []string{
					"tc-code-latest", "auto", "hy4", "hy4-flash", "hy3", "glm-5.4", "glm-5.3", "glm-5.3-flash",
					"glm-5.3-flashx", "glm-5.2", "kimi-k3.1-pro", "kimi-k3.1-pro-highspeed", "kimi-k3", "kimi-k2.7-code",
					"kimi-k2.7-code-highspeed", "kimi-k2.6", "deepseek-v4.1-flash-1017", "deepseek-v4.1-flash",
					"deepseek-v4-pro", "deepseek-v4-pro-0813", "deepseek-v4-pro-202606", "minimax-m3.1-flash", "minimax-m3",
					"mimo-v2.6-pro", "mimo-v2.6-flash",
				},
			},
			{ID: "cn", Name: "Pay as you go · China",
				Endpoints: map[string]string{"openai": "https://tokenhub.tencentmaas.com/v1", "anthropic": "https://tokenhub.tencentmaas.com"},
				Website:   "https://cloud.tencent.com/document/product/1823/130078",
				KeysURL:   "https://console.cloud.tencent.com/tokenhub/apikey",
			},
			{ID: "intl", Name: "Pay as you go · Global",
				Endpoints: map[string]string{"openai": "https://tokenhub-intl.tencentmaas.com/v1", "anthropic": "https://tokenhub-intl.tencentmaas.com"},
				Website:   "https://www.tencentcloud.com/document/product/1300/78939",
				KeysURL:   "https://console.tencentcloud.com/tokenhub/apikey",
			},
			{ID: "enterprise-intl", Name: "Enterprise plan · Global",
				Endpoints: map[string]string{
					"openai":    "https://tokenhub-intl.tencentmaas.com/plan/v3",
					"anthropic": "https://tokenhub-intl.tencentmaas.com/plan/anthropic",
				},
				Website: "https://cloud.tencent.com/document/product/1823/130659",
				KeysURL: "https://console.tencentcloud.com/tokenhub/tokenplan",
				DefaultModels: []string{
					"auto", "hy4", "hy4-flash", "glm-5.3", "glm-5.3-flash", "glm-5.3-flashx", "glm-5.2", "kimi-k3.1-pro",
					"kimi-k3.1-pro-highspeed", "kimi-k3", "kimi-k2.7-code", "kimi-k2.7-code-highspeed",
					"deepseek-v4.1-flash-1017", "deepseek-v4.1-flash", "deepseek-v4-pro", "deepseek-v4-pro-0813",
					"deepseek-v4-pro-202606", "minimax-m3.1-flash", "minimax-m3", "mimo-v2.6-pro", "mimo-v2.6-flash",
				},
			},
		},
	},
	{ID: "huaweicloud", Name: "Huawei Cloud MaaS", Icon: "huaweicloud-color", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{
			"openai":    "https://api.modelarts-maas.com/plan/v2",
			"anthropic": "https://api.modelarts-maas.com/plan/anthropic",
		},
		Website:       "https://support.huaweicloud.com/Token-plan-maas/tokenplan-maas-0001.html",
		KeysURL:       "https://console.huaweicloud.com/modelarts/?#/model-studio/authmanage",
		DefaultModels: []string{"glm-5.3", "glm-5.1", "kimi-k2.6", "deepseek-v4.1-flash", "deepseek-v4-flash"},
		Note:          "Token Plan · 西南-贵阳一",
		RegionLabel:   "Plan",
		Regions: []ProviderPresetRegion{
			{ID: "plan", Name: "Token Plan",
				Endpoints: map[string]string{
					"openai":    "https://api.modelarts-maas.com/plan/v2",
					"anthropic": "https://api.modelarts-maas.com/plan/anthropic",
				},
			},
			{ID: "api", Name: "Pay as you go",
				Endpoints: map[string]string{
					"openai":    "https://api.modelarts-maas.com/openai/v1",
					"anthropic": "https://api.modelarts-maas.com/anthropic",
				},
			},
		},
	},
	{ID: "volcengine", Name: "Volcengine Ark", Icon: "volcengine-color", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{
			"openai":    "https://ark.cn-beijing.volces.com/api/coding/v3",
			"anthropic": "https://ark.cn-beijing.volces.com/api/coding",
		},
		Website:     "https://www.volcengine.com/docs/82379/1925114",
		KeysURL:     "https://ark.volcengine.com/region:cn-beijing/apikey",
		Note:        "火山方舟 · Coding / Agent Plan",
		NoList:      true,
		RegionLabel: "Plan",
		Regions: []ProviderPresetRegion{
			{ID: "coding", Name: "Coding Plan",
				Endpoints: map[string]string{
					"openai":    "https://ark.cn-beijing.volces.com/api/coding/v3",
					"anthropic": "https://ark.cn-beijing.volces.com/api/coding",
				},
				DefaultModels: arkPlanModels,
			},
			{ID: "agent", Name: "Agent Plan",
				Endpoints: map[string]string{
					"openai":    "https://ark.cn-beijing.volces.com/api/plan/v3",
					"anthropic": "https://ark.cn-beijing.volces.com/api/plan",
				},
				DefaultModels: arkAgentPlanModels,
			},
			{ID: "api", Name: "Pay as you go",
				Endpoints: map[string]string{"openai": "https://ark.cn-beijing.volces.com/api/v3"},
				Lists:     true,
			},
		},
	},
	{ID: "qwen", Name: "Qwen", Icon: "qwen-color", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{
			"openai":    "https://dashscope-intl.aliyuncs.com/compatible-mode/v1",
			"anthropic": "https://dashscope-intl.aliyuncs.com/apps/anthropic",
		},
		Website: "https://modelstudio.console.alibabacloud.com",
		KeysURL: "https://modelstudio.console.alibabacloud.com/?tab=playground#/api-key",
		Note:    "DashScope · intl",
	},
	{ID: "qwen-cn", Name: "Qwen (China)", Icon: "qwen-color", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{
			"openai":    "https://dashscope.aliyuncs.com/compatible-mode/v1",
			"anthropic": "https://dashscope.aliyuncs.com/apps/anthropic",
		},
		Website: "https://bailian.console.aliyun.com",
		KeysURL: "https://bailian.console.aliyun.com/?tab=model#/api-key",
		Note:    "DashScope · China",
	},
	{ID: "qwen-token-plan", Name: "Qwen Token Plan", Icon: "qwen-color", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{
			"openai":    "https://token-plan.maas.qianwenaiapi.com/compatible-mode/v1",
			"anthropic": "https://token-plan.maas.qianwenaiapi.com/apps/anthropic",
		},
		Website:       "https://platform.qianwenai.com/docs/token-plan/overview",
		KeysURL:       "https://platform.qianwenai.com/home/analytics/token-plan/individual",
		DefaultModels: alibabaPlanModels,
		Note:          "Qwen AI platform · subscription",
	},
	{ID: "bailian-token-plan", Name: "Bailian Token Plan", Icon: "bailian-color", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{
			"openai":    "https://token-plan.cn-beijing.maas.aliyuncs.com/compatible-mode/v1",
			"anthropic": "https://token-plan.cn-beijing.maas.aliyuncs.com/apps/anthropic",
		},
		Website:       "https://help.aliyun.com/zh/model-studio/token-plan-overview",
		KeysURL:       "https://bailian.console.aliyun.com/cn-beijing/subscription/token-plan/personal",
		DefaultModels: alibabaPlanModels,
		Note:          "Alibaba Cloud Bailian · subscription",
	},
	{ID: "alibaba-token-plan", Name: "Alibaba Cloud Token Plan", Icon: "bailian-color", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{
			"openai":    "https://token-plan.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1",
			"anthropic": "https://token-plan.ap-southeast-1.maas.aliyuncs.com/apps/anthropic",
		},
		Website:       "https://www.alibabacloud.com/help/en/model-studio/token-plan-personal-quick-start",
		KeysURL:       "https://modelstudio.console.alibabacloud.com/ap-southeast-1/?tab=globalset#/efm/token_plan",
		DefaultModels: alibabaPlanModels,
		Note:          "Alibaba Cloud Model Studio · subscription",
	},
	{ID: "qwencloud-token-plan", Name: "Qwen Cloud Token Plan", Icon: "qwen-color", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{
			"openai":    "https://token-plan.maas.qwencloudapi.com/compatible-mode/v1",
			"anthropic": "https://token-plan.maas.qwencloudapi.com/apps/anthropic",
		},
		Website:       "https://docs.qwencloud.com/token-plan/overview",
		KeysURL:       "https://home.qwencloud.com/analytics/token-plan/individual",
		DefaultModels: alibabaPlanModels,
		Note:          "Qwen Cloud · subscription",
	},
	{ID: "qwencloud", Name: "Qwen Cloud", Icon: "qwen-color", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{"openai": qwenCloudChat("ap-southeast-1"), "anthropic": qwenCloudAnthropic("ap-southeast-1")},
		Website:   "https://docs.qwencloud.com/developer-guides/getting-started/regions",
		KeysURL:   "https://home.qwencloud.com/api-keys",
		Note:      "Qwen Cloud · pay as you go",
		Regions:   qwenCloudRegions("ap-southeast-1", "us-east-1", "eu-central-1", "ap-northeast-1", "cn-hongkong", "cn-beijing"),
	},
	{ID: "mistral", Name: "Mistral", Icon: "mistral-color", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.mistral.ai/v1"},
		Website:   "https://console.mistral.ai",
		KeysURL:   "https://console.mistral.ai/api-keys",
		Note:      "API key or Vibe plan",
	},
	{ID: "groq", Name: "Groq", Icon: "groq", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.groq.com/openai/v1"},
		Website:   "https://console.groq.com",
		KeysURL:   "https://console.groq.com/keys",
	},
	{ID: "bedrock", Name: "Amazon Bedrock", Icon: "bedrock-color", Kind: "vendor", Protocol: "anthropic",
		Endpoints: map[string]string{"openai": bedrockChat("us-east-1"), "anthropic": bedrockAnthropic("us-east-1")},
		Website:   "https://aws.amazon.com/bedrock/",
		KeysURL:   "https://console.aws.amazon.com/bedrock/home#/api-keys",
		DefaultModels: []string{
			"global.anthropic.claude-opus-5-5", "global.anthropic.claude-opus-5-6", "global.anthropic.claude-sonnet-5-6",
			"global.anthropic.claude-haiku-5-5", "global.anthropic.claude-sonnet-5-5",
			"global.anthropic.claude-sonnet-5", "global.anthropic.claude-opus-5", "global.anthropic.claude-fable-5-2",
			"global.anthropic.claude-fable-5-1", "global.anthropic.claude-opus-4-8", "global.anthropic.claude-opus-4-7",
			"global.anthropic.claude-haiku-4-5-20251001-v1:0", "global.openai.gpt-6.3-astra", "global.openai.gpt-6.2-sol",
			"global.openai.gpt-6-astra", "global.openai.gpt-6-sol",
			"global.openai.gpt-6-luna", "openai.gpt-oss-120b-1:0", "openai.gpt-oss-20b-1:0",
			"qwen.qwen3-coder-480b-a35b-v1:0", "deepseek.v3.2", "moonshotai.kimi-k2.5", "zai.glm-5",
			"minimax.minimax-m2.5",
		},
		Note:    "Bedrock API key",
		NoList:  true,
		Regions: bedrockRegions("us-east-1", "us-east-2", "us-west-2", "eu-central-1", "eu-west-1", "eu-west-3", "ap-northeast-1", "ap-southeast-1", "ap-southeast-2", "ap-south-1"),
	},
	{ID: "bedrock-mantle", Name: "Amazon Bedrock (Mantle)", Icon: "bedrock-color", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{"openai": mantleOpenAIBase("us-east-1"), "anthropic": mantleAnthropic("us-east-1")},
		Website:   "https://docs.aws.amazon.com/bedrock/latest/userguide/endpoints.html",
		KeysURL:   "https://console.aws.amazon.com/bedrock/home#/api-keys",
		Note:      "Bedrock API key",
		Regions:   mantleRegions("us-east-1", "us-east-2", "us-west-2", "eu-central-1", "eu-central-2", "eu-north-1", "eu-south-1", "eu-west-1", "eu-west-2", "ap-northeast-1", "ap-northeast-2", "ap-south-1", "ap-southeast-1", "ap-southeast-2", "ap-southeast-3", "ap-southeast-4", "sa-east-1"),
	},
	{ID: "azure", Name: "Azure OpenAI", Icon: "azure-color", Kind: "vendor", Protocol: "openai",
		Endpoints:           map[string]string{"openai": ""},
		Website:             "https://ai.azure.com",
		KeysURL:             "https://portal.azure.com/#view/Microsoft_Azure_ProjectOxford/CognitiveServicesHub/~/OpenAI",
		Note:                "your resource's endpoint and key",
		EndpointPlaceholder: "https://<resource>.openai.azure.com",
		EndpointHint:        "Your resource's endpoint, from Keys and Endpoint in the Azure portal. Once added, SlimeBot asks the resource for its deployments with this key, over its v1 API; the deployments' names are the model ids.",
	},
	{ID: "ollama-cloud", Name: "Ollama Cloud", Icon: "ollama", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://ollama.com/v1", "anthropic": "https://ollama.com"},
		Website:   "https://docs.ollama.com/cloud",
		KeysURL:   "https://ollama.com/settings/keys",
		Note:      "cloud models, with an API key",
	},
	{ID: "nous", Name: "Nous Portal", Icon: "nousresearch", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://inference-api.nousresearch.com/v1"},
		Website:   "https://portal.nousresearch.com",
		KeysURL:   "https://portal.nousresearch.com",
		Note:      "Nous Research · Hermes and other models",
	},
	{ID: "perplexity", Name: "Perplexity", Icon: "perplexity-color", Kind: "vendor", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.perplexity.ai/orchestrator/v1", "anthropic": "https://api.perplexity.ai/orchestrator"},
		Website:   "https://docs.perplexity.ai/docs/orchestrator/quickstart",
		KeysURL:   "https://console.perplexity.ai/project/keys",
		Note:      "Orchestrator API · Perplexity and other models",
	},
	{ID: "openrouter", Name: "OpenRouter", Icon: "openrouter", Kind: "relay", Protocol: "openai",
		Endpoints:   map[string]string{"openai": "https://openrouter.ai/api/v1", "anthropic": "https://openrouter.ai/api"},
		Website:     "https://openrouter.ai",
		KeysURL:     "https://openrouter.ai/keys",
		HeaderHints: []string{"HTTP-Referer", "X-OpenRouter-Title"},
	},
	{ID: "vercel", Name: "Vercel AI Gateway", Icon: "vercel", Kind: "relay", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://ai-gateway.vercel.sh/v1", "anthropic": "https://ai-gateway.vercel.sh"},
		Website:   "https://vercel.com/docs/ai-gateway",
		KeysURL:   "https://vercel.com/d?to=%2F%5Bteam%5D%2F%7E%2Fai-gateway%2Fapi-keys",
	},
	{ID: "gmicloud", Name: "GMI Cloud", Icon: "gmicloud", Kind: "relay", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.gmi-serving.com/v1"},
		Website:   "https://www.gmicloud.ai",
		KeysURL:   "https://console.gmicloud.ai",
	},
	{ID: "nebius", Name: "Nebius Token Factory", Icon: "nebius", Kind: "relay", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.tokenfactory.nebius.com/v1"},
		Website:   "https://docs.tokenfactory.nebius.com",
		KeysURL:   "https://tokenfactory.nebius.com/project/api-keys",
	},
	{ID: "synthetic", Name: "Synthetic", Icon: "synthetic", Kind: "relay", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.synthetic.new/openai/v1", "anthropic": "https://api.synthetic.new/anthropic"},
		Website:   "https://dev.synthetic.new/docs/api/overview",
		KeysURL:   "https://synthetic.new/settings/api",
	},
	{ID: "aiand", Name: "ai&", Icon: "aiand", Kind: "relay", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.aiand.com/v1", "anthropic": "https://api.aiand.com"},
		Website:   "https://docs.aiand.com",
		KeysURL:   "https://console.aiand.com",
	},
	{ID: "opencode-go", Name: "OpenCode Go", Icon: "opencode", Kind: "relay", Protocol: "openai",
		Endpoints: map[string]string{
			"openai":    "https://opencode.ai/inference/go/openai/v1",
			"anthropic": "https://opencode.ai/inference/go/anthropic",
			"gemini":    "https://opencode.ai/inference/go/google/v1beta",
		},
		Website: "https://opencode.ai/docs/go",
		KeysURL: "https://opencode.ai/auth",
		Note:    "open coding models, $10/month",
	},
	{ID: "clinepass", Name: "ClinePass", Icon: "cline", Kind: "relay", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.cline.bot/api/v1"},
		Website:   "https://docs.cline.bot/getting-started/clinepass",
		KeysURL:   "https://app.cline.bot",
		DefaultModels: []string{
			"cline-pass/glm-5.3", "cline-pass/glm-5.3-flash", "cline-pass/kimi-k3", "cline-pass/deepseek-v4-pro",
			"cline-pass/deepseek-v4.1-flash", "cline-pass/mimo-v2.5", "cline-pass/mimo-v2.5-pro",
			"cline-pass/minimax-m3", "cline-pass/muse-spark-1.3-contributor", "cline-pass/qwen3.8-max",
			"cline-pass/qwen3.7-max", "cline-pass/qwen3.7-plus",
		},
		Note:        "open coding models, $9.99/month",
		ModelPrefix: "cline-pass/",
	},
	{ID: "opencode-zen", Name: "OpenCode Zen", Icon: "opencode", Kind: "relay", Protocol: "openai",
		Endpoints: map[string]string{
			"openai":    "https://opencode.ai/zen/v1",
			"anthropic": "https://opencode.ai/zen",
			"gemini":    "https://opencode.ai/zen/v1",
		},
		Website: "https://opencode.ai/docs/zen",
		KeysURL: "https://opencode.ai/auth",
		NoKey:   true,
		KeyHint: "optional: free models need no key",
	},
	{ID: "kilo", Name: "Kilo Gateway", Icon: "kilo", Kind: "relay", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.kilo.ai/api/openrouter"},
		Website:   "https://kilo.ai/docs/gateway",
		KeysURL:   "https://app.kilo.ai",
		Note:      "free models with no key",
		NoKey:     true,
		KeyHint:   "optional: free models need no key",
	},
	{ID: "commandcode", Name: "Command Code", Icon: "commandcode", Kind: "relay", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.commandcode.ai/provider/v1", "anthropic": "https://api.commandcode.ai/provider"},
		Website:   "https://commandcode.ai/docs/provider",
		KeysURL:   "https://commandcode.ai/settings/keys",
	},
	{ID: "together", Name: "Together AI", Icon: "together-color", Kind: "relay", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.together.xyz/v1"},
		Website:   "https://api.together.ai",
		KeysURL:   "https://api.together.ai/settings/api-keys",
	},
	{ID: "fireworks", Name: "Fireworks", Icon: "fireworks-color", Kind: "relay", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.fireworks.ai/inference/v1"},
		Website:   "https://fireworks.ai",
		KeysURL:   "https://app.fireworks.ai/settings/users/api-keys",
	},
	{ID: "fireworks-nexus", Name: "Fireworks Nexus", Icon: "fireworks-color", Kind: "relay", Protocol: "openai",
		Endpoints:     map[string]string{"openai": "https://api.fireworks.ai/inference/v1", "anthropic": "https://api.fireworks.ai/inference"},
		Website:       "https://docs.fireworks.ai/nexus",
		KeysURL:       "https://nexus.fireworks.ai/settings/api-keys",
		DefaultModels: []string{"auto"},
		Note:          "Nexus Auto · Pro, Team, Enterprise",
		NoList:        true,
		HeaderHints:   []string{"x-anthropic-api-key", "x-openai-api-key"},
	},
	{ID: "siliconflow", Name: "SiliconFlow", Icon: "siliconcloud-color", Kind: "relay", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.siliconflow.cn/v1"},
		Website:   "https://cloud.siliconflow.cn",
		KeysURL:   "https://cloud.siliconflow.cn/account/ak",
		Regions: []ProviderPresetRegion{
			{ID: "cn", Name: "China",
				Endpoints: map[string]string{"openai": "https://api.siliconflow.cn/v1"},
			},
			{ID: "intl", Name: "Global",
				Endpoints: map[string]string{"openai": "https://api.siliconflow.com/v1"},
				Website:   "https://cloud.siliconflow.com",
				KeysURL:   "https://cloud.siliconflow.com/account/ak",
			},
		},
	},
	{ID: "nvidia", Name: "NVIDIA NIM", Icon: "nvidia-color", Kind: "relay", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://integrate.api.nvidia.com/v1"},
		Website:   "https://build.nvidia.com",
		KeysURL:   "https://build.nvidia.com/settings/api-keys",
	},
	{ID: "modelscope", Name: "ModelScope", Icon: "modelscope-color", Kind: "relay", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api-inference.modelscope.cn/v1"},
		Website:   "https://modelscope.cn/docs/model-service/API-Inference/intro",
		KeysURL:   "https://modelscope.cn/my/myaccesstoken",
		Note:      "魔搭 · API-Inference",
		Regions: []ProviderPresetRegion{
			{ID: "cn", Name: "China",
				Endpoints: map[string]string{"openai": "https://api-inference.modelscope.cn/v1"},
			},
			{ID: "intl", Name: "Global",
				Endpoints: map[string]string{"openai": "https://api-inference.modelscope.ai/v1"},
				Website:   "https://modelscope.ai/docs/model-service/API-Inference/intro",
				KeysURL:   "https://modelscope.ai/my/myaccesstoken",
			},
		},
	},
	{ID: "aihubmix", Name: "AiHubMix", Icon: "aihubmix-color", Kind: "relay", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://aihubmix.com/v1", "anthropic": "https://aihubmix.com"},
		Website:   "https://aihubmix.com",
		KeysURL:   "https://console.aihubmix.com/token",
	},
	{ID: "pipellm", Name: "PipeLLM", Icon: "pipellm-color", Kind: "relay", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.pipellm.ai/openai/v1", "anthropic": "https://api.pipellm.ai"},
		Website:   "https://www.pipellm.ai",
		KeysURL:   "https://console.pipellm.ai",
	},
	{ID: "302ai", Name: "302.AI", Icon: "ai302-color", Kind: "relay", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.302.ai/v1", "anthropic": "https://api.302.ai"},
		Website:   "https://302.ai",
		KeysURL:   "https://302.ai/api-keys/list",
	},
	{ID: "cherryin", Name: "CherryIN", Icon: "cherryin-color", Kind: "relay", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://open.cherryin.ai/v1", "anthropic": "https://open.cherryin.ai"},
		Website:   "https://open.cherryin.ai",
		KeysURL:   "https://open.cherryin.ai/console/token",
	},
	{ID: "yylx", Name: "鱼鱼连线", Icon: "yylx", Kind: "relay", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://app.yylx.io/v1", "anthropic": "https://app.yylx.io"},
		Website:   "https://yylx.io",
		KeysURL:   "https://app.yylx.io/keys",
		Regions: []ProviderPresetRegion{
			{ID: "auto", Name: "Auto",
				Endpoints: map[string]string{"openai": "https://app.yylx.io/v1", "anthropic": "https://app.yylx.io"},
			},
			{ID: "global", Name: "Global",
				Endpoints: map[string]string{"openai": "https://global.yylx.io/v1", "anthropic": "https://global.yylx.io"},
			},
			{ID: "cn", Name: "China Mainland",
				Endpoints: map[string]string{"openai": "https://cn.yylx.io/v1", "anthropic": "https://cn.yylx.io"},
			},
		},
	},
	{ID: "aigocode", Name: "AIGoCode", Icon: "aigocode", Kind: "relay", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://api.aigocode.dev/v1", "anthropic": "https://api.aigocode.dev"},
		Website:   "https://www.aigocode.net",
		KeysURL:   "https://www.aigocode.net/dashboard/keys",
	},
	{ID: "packyapi", Name: "PackyAPI", Icon: "packyapi", Kind: "relay", Protocol: "openai",
		Endpoints: map[string]string{"openai": "https://cf.api.fan/v1", "anthropic": "https://cf.api.fan"},
		Website:   "https://www.packyapi.net",
		KeysURL:   "https://www.packyapi.ai/console/token",
	},
	{ID: "ollama", Name: "Ollama", Icon: "ollama", Kind: "local", Protocol: "openai",
		Endpoints: map[string]string{"openai": "http://localhost:11434/v1", "anthropic": "http://localhost:11434"},
		Website:   "https://ollama.com",
		Note:      "your local models",
		NoKey:     true,
	},
	{ID: "lmstudio", Name: "LM Studio", Icon: "lmstudio", Kind: "local", Protocol: "openai",
		Endpoints: map[string]string{"openai": "http://localhost:1234/v1"},
		Website:   "https://lmstudio.ai",
		Note:      "local server, port 1234 by default",
		NoKey:     true,
	},
	{ID: "omlx", Name: "oMLX", Icon: "omlx", Kind: "local", Protocol: "openai",
		Endpoints: map[string]string{"openai": "http://localhost:8000/v1", "anthropic": "http://localhost:8000"},
		Website:   "https://omlx.ai",
		Note:      "local server, port 8000 by default",
		NoKey:     true,
	},
	{ID: "gpustack", Name: "GPUStack", Icon: "gpustack", Kind: "local", Protocol: "openai",
		Endpoints: map[string]string{"openai": "http://localhost/v1"},
		Website:   "https://github.com/gpustack/gpustack",
		Note:      "your own server and API key",
		NoKey:     true,
	},
	{ID: "mlx-serve", Name: "MLX-Serve", Icon: "mlx-serve", Kind: "local", Protocol: "openai",
		Endpoints: map[string]string{"openai": "http://localhost:11234/v1", "anthropic": "http://localhost:11234"},
		Website:   "https://github.com/ddalcu/mlx-serve",
		Note:      "local server, port 11234 by default",
		NoKey:     true,
	},
	{ID: "llamacpp", Name: "llama.cpp", Icon: "llamacpp", Kind: "local", Protocol: "openai",
		Endpoints: map[string]string{"openai": "http://localhost:9931/v1", "anthropic": "http://localhost:9931"},
		Website:   "https://github.com/ggml-org/llama.cpp",
		Note:      "local server, port 9931 by default",
		NoKey:     true,
	},
	{ID: "strata", Name: "Strata", Icon: "strata", Kind: "local", Protocol: "openai",
		Endpoints: map[string]string{"openai": "http://localhost:8080/v1", "anthropic": "http://localhost:8080"},
		Website:   "https://github.com/Niko1221/Strata",
		Note:      "local server, port 8080 by default",
		NoKey:     true,
	},
	{ID: "magnitude", Name: "Magnitude", Icon: "magnitude", Kind: "local", Protocol: "openai",
		Endpoints: map[string]string{"openai": "http://localhost:10100/inference/v1", "anthropic": "http://localhost:10100/inference/anthropic"},
		Website:   "https://github.com/magnitudedev/magnitude",
		Note:      "local server, port 10100 by default",
		NoKey:     true,
	},
}

func bedrockChat(region string) string {
	return "https://bedrock-runtime." + region + ".amazonaws.com/openai/v1"
}

func bedrockAnthropic(region string) string {
	return "https://bedrock-runtime." + region + ".amazonaws.com/anthropic"
}

func qwenCloudRegions(ids ...string) []ProviderPresetRegion {
	out := make([]ProviderPresetRegion, len(ids))
	for i, id := range ids {
		out[i] = ProviderPresetRegion{ID: id, Name: id, Endpoints: map[string]string{"openai": qwenCloudChat(id), "anthropic": qwenCloudAnthropic(id)}}
	}
	return out
}

func qwenCloudChat(region string) string {
	return "https://" + region + ".maas.qwencloudapi.com/compatible-mode/v1"
}

func qwenCloudAnthropic(region string) string {
	return "https://" + region + ".maas.qwencloudapi.com/apps/anthropic"
}

func bedrockRegions(ids ...string) []ProviderPresetRegion {
	out := make([]ProviderPresetRegion, len(ids))
	for i, id := range ids {
		out[i] = ProviderPresetRegion{ID: id, Name: id, Endpoints: map[string]string{"openai": bedrockChat(id), "anthropic": bedrockAnthropic(id)}}
	}
	return out
}

func mantleOpenAIBase(region string) string {
	return "https://bedrock-mantle." + region + ".api.aws/v1"
}

func mantleAnthropic(region string) string {
	return "https://bedrock-mantle." + region + ".api.aws/anthropic"
}

func mantleRegions(ids ...string) []ProviderPresetRegion {
	out := make([]ProviderPresetRegion, len(ids))
	for i, id := range ids {
		out[i] = ProviderPresetRegion{ID: id, Name: id, Endpoints: map[string]string{"openai": mantleOpenAIBase(id), "anthropic": mantleAnthropic(id)}}
	}
	return out
}

var moreProviderIcons = []string{
	"ai21", "ai360-color", "alibaba-color", "alibabacloud-color", "anyscale-color", "aws", "azureai-color",
	"baichuan-color", "baidu-color", "bailian-color", "baseten", "burncloud-color", "bytedance-color", "cerebras",
	"chatglm-color", "chutes", "codebuddy-color", "cohere-color", "cometapi-color", "copilot-color", "coze",
	"deepinfra-color", "deepmind-color", "doubao-color", "featherless-color", "friendli", "gemma-color", "giteeai",
	"github", "glama", "gmicloud", "google-color", "grok", "huawei-color", "huggingface-color",
	"hunyuan-color", "hyperbolic-color", "iflytekcloud-color", "inference", "infinigence-color", "internlm-color", "jina",
	"kilocode", "kling-color", "lambda", "leptonai-color", "liquid", "llmapi", "longcat",
	"metaai-color", "microsoft-color", "monica-color", "morph-color", "nebius", "newapi-color", "nousresearch",
	"nova-color", "novita-color", "openwebui", "parasail", "perplexity-color", "phala-color", "poe",
	"ppio-color", "qiniu-color", "reka", "replicate", "roocode", "sambanova-color", "sensenova-color",
	"snowflake-color", "sophnet-color", "spark-color", "straico-color", "submodel-color", "targon-color", "tencent-color",
	"tiangong-color", "upstage-color", "venice-color", "vertexai-color", "vllm-color", "voyage-color", "wenxin-color",
	"windsurf", "workersai-color", "xiaomimimo", "xinference-color", "yi", "yuanbao-color", "zenmux",
	"zeroone",
}

func knownProviderIcon(icon string) bool {
	return slices.Contains(moreProviderIcons, icon) ||
		slices.ContainsFunc(providerPresets, func(p ProviderPreset) bool { return p.Icon == icon })
}
