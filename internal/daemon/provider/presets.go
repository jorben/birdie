package provider

import "github.com/jorben/birdie/pkg/api"

// Preset 是一个预设（docs/m1/01-plan.md §6.2）。
type Preset struct {
	api.Preset
	// Catalog 是对应的 models.dev provider，按顺序优先查找元数据。
	Catalog []string
	// List 是拉模型列表用的协议："gemini" 表示用 Gemini 原生接口；空表示按端点自动选
	// （chat / responses → anthropic → gemini）。
	List string
}

// presets 的端点取自 magpie 快照 6dbd6e5 的 internal/provider/presets.go，不凭记忆写：
// Kimi、智谱、MiniMax、火山方舟、百炼（DashScope）、OpenRouter、Ollama、LM Studio 都和那里一致。
// 例外：Google 的 gemini 端点（Gemini 原生 API 的 v1beta）magpie 的预设里没有，取自 Google 的官方文档。
// 火山方舟和智谱的 Coding Plan 没有可用的 /models，所以带固定的模型列表（取自 magpie 的
// arkPlanModels；智谱 Coding Plan 的模型交给用户手动添加）。
var presets = []Preset{
	{Preset: api.Preset{ID: "anthropic", Name: "Anthropic", Docs: "https://docs.anthropic.com", KeysURL: "https://console.anthropic.com/settings/keys",
		Regions: []api.PresetRegion{{ID: "default", Name: "Default", Endpoints: api.Endpoints{Anthropic: "https://api.anthropic.com"}}}},
		Catalog: []string{"anthropic"}},
	{Preset: api.Preset{ID: "openai", Name: "OpenAI", Docs: "https://platform.openai.com/docs", KeysURL: "https://platform.openai.com/api-keys",
		Regions: []api.PresetRegion{{ID: "default", Name: "Default", Endpoints: api.Endpoints{Chat: "https://api.openai.com/v1", Responses: "https://api.openai.com/v1"}}}},
		Catalog: []string{"openai"}},
	{Preset: api.Preset{ID: "google", Name: "Google Gemini", Note: "Gemini Developer API", Docs: "https://ai.google.dev/gemini-api/docs", KeysURL: "https://aistudio.google.com/apikey",
		Regions: []api.PresetRegion{{ID: "default", Name: "Default", Endpoints: api.Endpoints{
			Chat: "https://generativelanguage.googleapis.com/v1beta/openai", Gemini: "https://generativelanguage.googleapis.com/v1beta"}}}},
		Catalog: []string{"google"}, List: "gemini"},
	{Preset: api.Preset{ID: "deepseek", Name: "DeepSeek", Docs: "https://api-docs.deepseek.com", KeysURL: "https://platform.deepseek.com/api_keys",
		Regions: []api.PresetRegion{{ID: "default", Name: "Default", Endpoints: api.Endpoints{
			Chat: "https://api.deepseek.com/v1", Responses: "https://api.deepseek.com/v1", Anthropic: "https://api.deepseek.com/anthropic"}}}},
		Catalog: []string{"deepseek"}},
	{Preset: api.Preset{ID: "kimi", Name: "Kimi", Note: "Moonshot AI", Docs: "https://platform.moonshot.ai/docs", KeysURL: "https://platform.kimi.ai/console/api-keys",
		RegionLabel: "Region", Regions: []api.PresetRegion{
			{ID: "global", Name: "Global", Endpoints: api.Endpoints{Chat: "https://api.moonshot.ai/v1", Anthropic: "https://api.moonshot.ai/anthropic"}},
			{ID: "cn", Name: "China", Endpoints: api.Endpoints{Chat: "https://api.moonshot.cn/v1", Anthropic: "https://api.moonshot.cn/anthropic"}},
		}},
		Catalog: []string{"moonshotai", "moonshotai-cn"}},
	{Preset: api.Preset{ID: "zhipu", Name: "Zhipu GLM", Note: "智谱", Docs: "https://open.bigmodel.cn", KeysURL: "https://open.bigmodel.cn/usercenter/proj-mgmt/apikeys",
		RegionLabel: "Plan", Regions: []api.PresetRegion{
			{ID: "api", Name: "Pay as you go", Endpoints: api.Endpoints{Chat: "https://open.bigmodel.cn/api/paas/v4", Anthropic: "https://open.bigmodel.cn/api/anthropic"}},
			{ID: "coding", Name: "Coding Plan", Endpoints: api.Endpoints{Chat: "https://open.bigmodel.cn/api/coding/paas/v4", Responses: "https://open.bigmodel.cn/api/v1", Anthropic: "https://open.bigmodel.cn/api/anthropic"}},
		}},
		Catalog: []string{"zhipuai", "zhipuai-coding-plan"}},
	{Preset: api.Preset{ID: "minimax", Name: "MiniMax", Docs: "https://platform.minimax.io", KeysURL: "https://platform.minimax.io/user-center/basic-information/interface-key",
		RegionLabel: "Region", Regions: []api.PresetRegion{
			{ID: "global", Name: "Global", Endpoints: api.Endpoints{Chat: "https://api.minimax.io/v1", Anthropic: "https://api.minimax.io/anthropic"}},
			{ID: "cn", Name: "China", Endpoints: api.Endpoints{Chat: "https://api.minimaxi.com/v1", Anthropic: "https://api.minimaxi.com/anthropic"}},
		}},
		Catalog: []string{"minimax", "minimax-cn"}},
	{Preset: api.Preset{ID: "volcengine", Name: "Volcengine Ark", Note: "火山方舟", Docs: "https://www.volcengine.com/docs/82379", KeysURL: "https://ark.volcengine.com/region:cn-beijing/apikey",
		RegionLabel: "Plan", Regions: []api.PresetRegion{
			{ID: "api", Name: "Pay as you go", Endpoints: api.Endpoints{Chat: "https://ark.cn-beijing.volces.com/api/v3", Responses: "https://ark.cn-beijing.volces.com/api/v3"}},
			{ID: "coding", Name: "Coding Plan", Endpoints: api.Endpoints{Chat: "https://ark.cn-beijing.volces.com/api/coding/v3", Responses: "https://ark.cn-beijing.volces.com/api/coding/v3", Anthropic: "https://ark.cn-beijing.volces.com/api/coding"},
				Models: []string{"ark-code-latest", "doubao-seed-evolving", "doubao-seed-2.1-pro", "doubao-seed-2.1-lite", "doubao-seed-2.0-mini", "minimax-m3",
					"glm-5.3", "glm-5.3-flash", "deepseek-v4.1-flash", "deepseek-v4.1-flash-economy", "deepseek-v4-flash", "deepseek-v4-pro",
					"kimi-k2.8-preview", "kimi-k3", "kimi-k3.1-pro"}},
		}},
		Catalog: []string{"volcengine", "volcengine-coding-plan"}},
	{Preset: api.Preset{ID: "bailian", Name: "Alibaba Bailian", Note: "百炼 · DashScope", Docs: "https://help.aliyun.com/zh/model-studio", KeysURL: "https://bailian.console.aliyun.com/?tab=model#/api-key",
		RegionLabel: "Region", Regions: []api.PresetRegion{
			{ID: "cn", Name: "China", Endpoints: api.Endpoints{Chat: "https://dashscope.aliyuncs.com/compatible-mode/v1", Anthropic: "https://dashscope.aliyuncs.com/apps/anthropic"}},
			{ID: "intl", Name: "International", Endpoints: api.Endpoints{Chat: "https://dashscope-intl.aliyuncs.com/compatible-mode/v1", Anthropic: "https://dashscope-intl.aliyuncs.com/apps/anthropic"}},
		}},
		Catalog: []string{"alibaba-cn", "alibaba"}},
	{Preset: api.Preset{ID: "openrouter", Name: "OpenRouter", Docs: "https://openrouter.ai/docs", KeysURL: "https://openrouter.ai/keys",
		Regions: []api.PresetRegion{{ID: "default", Name: "Default", Endpoints: api.Endpoints{Chat: "https://openrouter.ai/api/v1", Anthropic: "https://openrouter.ai/api"}}}},
		Catalog: []string{"openrouter"}},
	{Preset: api.Preset{ID: "ollama", Name: "Ollama", Note: "local models", Docs: "https://ollama.com", NoKey: true,
		Regions: []api.PresetRegion{{ID: "default", Name: "Default", Endpoints: api.Endpoints{Chat: "http://localhost:11434/v1", Anthropic: "http://localhost:11434"}}}}},
	{Preset: api.Preset{ID: "lmstudio", Name: "LM Studio", Note: "local server, port 1234 by default", Docs: "https://lmstudio.ai", NoKey: true,
		Regions: []api.PresetRegion{{ID: "default", Name: "Default", Endpoints: api.Endpoints{Chat: "http://localhost:1234/v1"}}}},
		Catalog: []string{"lmstudio"}},
	{Preset: api.Preset{ID: "custom", Name: "Custom endpoint", Note: "any OpenAI, Anthropic or Gemini compatible endpoint", Custom: true,
		Regions: []api.PresetRegion{{ID: "default", Name: "Default"}}}},
}

// Presets 返回全部预设（按展示顺序）。
func Presets() []Preset { return presets }

// FindPreset 按 id 找预设。
func FindPreset(id string) (Preset, bool) {
	for _, p := range presets {
		if p.ID == id {
			return p, true
		}
	}
	return Preset{}, false
}

// region 返回预设的区域；id 为空时是第一个。
func (p Preset) region(id string) (api.PresetRegion, bool) {
	if id == "" {
		return p.Regions[0], true
	}
	for _, r := range p.Regions {
		if r.ID == id {
			return r, true
		}
	}
	return api.PresetRegion{}, false
}
