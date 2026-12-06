package wire

import "strings"

// 推理档位只映射各协议的通用部分（docs/m1/01-plan.md §7.4 G3）：
//   - Chat：reasoning_effort
//   - Responses：reasoning.effort（要推理文本时 summary 设为 auto）
//   - Anthropic：thinking.type enabled + budget_tokens；adaptive 时读 output_config.effort
//   - Gemini：generationConfig.thinkingConfig.thinkingBudget / thinkingLevel
//
// 厂商各自的写法（effort_*、reasoning_*、thinking_* 的变体）遇到具体问题再加。

// Efforts 是模型名后缀可以写的推理档位（§7.2）。off 等同 none。
var Efforts = []string{"none", "low", "medium", "high", "off"}

// NormalizeEffort 把各协议的写法统一成 IR 的档位；不认识的返回空。
func NormalizeEffort(s string) string {
	switch e := strings.ToLower(strings.TrimSpace(s)); e {
	case "off", "disabled", "none":
		return "none"
	case "minimal", "low", "medium", "high", "xhigh", "max":
		return e
	}
	return ""
}

// budgetFor 是档位对应的推理 token 预算（Anthropic 的 budget_tokens、Gemini 的 thinkingBudget）。
func budgetFor(effort string) int {
	switch effort {
	case "none":
		return 0
	case "minimal":
		return 1024
	case "low":
		return 2048
	case "medium":
		return 8192
	case "high":
		return 16384
	case "xhigh":
		return 24576
	case "max":
		return 32000
	}
	return 0
}

// effortForBudget 是预算对应的档位。
func effortForBudget(n int) string {
	switch {
	case n <= 0:
		return "none"
	case n <= 1024:
		return "minimal"
	case n <= 4096:
		return "low"
	case n <= 12288:
		return "medium"
	case n <= 20480:
		return "high"
	case n <= 28000:
		return "xhigh"
	}
	return "max"
}

// openAIEffort 是发给 OpenAI 系上游（reasoning_effort、reasoning.effort）的档位：xhigh、max
// 不是所有上游都认，降到 high。
func openAIEffort(e string) string {
	switch e {
	case "xhigh", "max":
		return "high"
	}
	return e
}
