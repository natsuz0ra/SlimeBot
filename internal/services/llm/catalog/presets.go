package catalog

import "slices"

var presets = map[string][]string{
	"anthropic": {"anthropic"}, "openai": {"openai"}, "google": {"google"}, "google-vertex": {"google-vertex", "google"},
	"deepseek": {"deepseek"}, "xai": {"xai"}, "meta": {"meta"}, "moonshot": {"moonshotai"}, "moonshot-cn": {"moonshotai"},
	"kimi-code": {"kimi-code-plan-global", "moonshotai"}, "kimi-code-cn": {"kimi-code-plan-cn", "moonshotai"},
	"zhipu": {"zhipuai"}, "zai": {"zai", "zhipuai"}, "minimax": {"minimax"}, "minimax-cn": {"minimax"},
	"stepfun": {"stepfun-ai-step-plan", "stepfun-ai", "stepfun"}, "stepfun-cn": {"stepfun-step-plan", "stepfun"},
	"xiaomi": {"xiaomi-token-plan-cn", "xiaomi"}, "longcat": {"longcat"}, "tencent-cloud": {"tencent-tokenhub", "tencent-token-plan"},
	"volcengine": {"volcengine-coding-plan", "volcengine"},
	"qwen":       {"alibaba", "alibaba-cn"}, "qwen-cn": {"alibaba", "alibaba-cn"}, "qwencloud": {"alibaba", "alibaba-cn"},
	"qwen-token-plan": {"alibaba-token-plan-cn", "alibaba-cn", "alibaba"}, "bailian-token-plan": {"alibaba-token-plan-cn", "alibaba-cn", "alibaba"},
	"alibaba-token-plan": {"alibaba-token-plan", "alibaba"}, "qwencloud-token-plan": {"alibaba-token-plan", "alibaba"},
	"mistral": {"mistral"}, "groq": {"groq"}, "bedrock": {"amazon-bedrock"}, "bedrock-mantle": {"amazon-bedrock"},
	"azure": {"azure", "openai"}, "ollama-cloud": {"ollama-cloud"}, "openrouter": {"openrouter"}, "vercel": {"vercel"},
	"nebius": {"nebius"}, "synthetic": {"synthetic"}, "aiand": {"aiand"}, "opencode-go": {"opencode-go"}, "opencode-zen": {"opencode"}, "together": {"togetherai"},
	"fireworks": {"fireworks-ai"}, "fireworks-nexus": {"fireworks-ai"}, "siliconflow": {"siliconflow"},
	"nvidia": {"nvidia"}, "modelscope": {"modelscope"},
}

var regionPresets = map[[2]string][]string{
	{"zhipu", "coding"}: {"zhipuai-coding-plan", "zhipuai"}, {"zai", "coding"}: {"zai-coding-plan", "zai", "zhipuai"},
	{"xiaomi", "plan-sgp"}: {"xiaomi-token-plan-sgp", "xiaomi"}, {"xiaomi", "plan-ams"}: {"xiaomi-token-plan-ams", "xiaomi"}, {"xiaomi", "api"}: {"xiaomi"},
	{"volcengine", "api"}: {"volcengine"}, {"stepfun", "api"}: {"stepfun-ai", "stepfun"}, {"stepfun-cn", "api"}: {"stepfun"},
	{"tencent-cloud", "plan"}: {"tencent-token-plan", "tencent-tokenhub"},
}

func PresetCatalogIDs(preset, region string) []string {
	if ids, ok := regionPresets[[2]string{preset, region}]; ok {
		return slices.Clone(ids)
	}
	return slices.Clone(presets[preset])
}
