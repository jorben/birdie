package main

import "fmt"

// 假数据：W3 之前没有真实的管理 API，界面先用它验证组件。

type provider struct {
	ID, Name, Protocols string
	Keys, Models        int
	Status              string
}

var fakeProviders = []provider{
	{"anthropic", "Anthropic", "anthropic", 2, 9, "正常"},
	{"openai", "OpenAI", "chat · responses", 1, 23, "正常"},
	{"deepseek", "DeepSeek 深度求索", "chat · anthropic", 3, 4, "冷却中"},
	{"kimi", "Kimi（月之暗面）", "chat · anthropic", 1, 6, "正常"},
	{"zhipu", "智谱 GLM", "chat · anthropic", 2, 8, "正常"},
	{"openrouter", "OpenRouter", "chat", 1, 312, "正常"},
	{"ollama", "Ollama（本机）", "chat", 0, 5, "离线"},
}

// 最近 14 天每个 provider 的 token 数（百万）。
func fakeUsage() (labels []string, series map[string][]float64) {
	series = map[string][]float64{}
	for d := 1; d <= 14; d++ {
		labels = append(labels, fmt.Sprintf("12/%02d", d))
	}
	for i, p := range []string{"anthropic", "deepseek", "openai"} {
		v := make([]float64, 14)
		for d := range v {
			v[d] = float64((d*7+i*13)%17+3) * float64(3-i) / 2
		}
		series[p] = v
	}
	return labels, series
}
