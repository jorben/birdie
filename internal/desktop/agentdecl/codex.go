package agentdecl

import (
	_ "embed"
	"encoding/json"
	"slices"
)

// codexPrompt 是 Codex 自己给它目录里没有的模型发的指令（openai/codex 的 models-manager/prompt.md，
// Apache-2.0；经 magpie internal/codexcat 取得，见 THIRD_PARTY_NOTICES）。model_catalog_json 的每一项
// 都要带指令：Codex 遇到既没有 base_instructions 也没有 instructions_template 的一项会整个目录加载失败。
//
//go:embed codex/prompt.md
var codexPrompt string

func init() { Generators["codex-model-catalog"] = codexCatalog }

// codexLevel、codexEntry 是 Codex 的 models.json 里的一项（参照 magpie codexcat 的 model，只取 Codex
// 要求的和改变行为的字段，其余用 Codex 的默认值）。
type codexLevel struct {
	Effort      string `json:"effort"`
	Description string `json:"description"`
}

type codexEntry struct {
	Slug          string       `json:"slug"`
	DisplayName   string       `json:"display_name"`
	Description   string       `json:"description"`
	Instructions  string       `json:"base_instructions"`
	DefaultEffort *string      `json:"default_reasoning_level"`
	Efforts       []codexLevel `json:"supported_reasoning_levels"`
	Shell         string       `json:"shell_type"`
	Visibility    string       `json:"visibility"`
	InAPI         bool         `json:"supported_in_api"`
	Priority      int          `json:"priority"`
	Verbosity     bool         `json:"support_verbosity"`
	DefVerbosity  *string      `json:"default_verbosity"`
	ApplyPatch    string       `json:"apply_patch_tool_type"`
	Truncation    struct {
		Mode  string `json:"mode"`
		Limit int    `json:"limit"`
	} `json:"truncation_policy"`
	Tools      []string `json:"experimental_supported_tools"`
	Modalities []string `json:"input_modalities"`
	// 模型的整个上下文窗口；Codex 按 effective_context_window_percent（95，和它自己目录里的每一项一样）
	// 算对话能用的部分。没有这个百分比时较新的 Codex 没有压缩的上限，长对话会撞上厂商的“太长”
	Context      *int     `json:"context_window,omitempty"`
	EffectivePct int      `json:"effective_context_window_percent"`
	Tiers        []string `json:"service_tiers"`
	// Codex 0.147 起必需（没有时整个目录加载失败）
	Parallel bool `json:"supports_parallel_tool_calls"`
	// Codex 0.145 之前必需；有推理档位的模型为 true，Codex 才发推理参数
	Summaries  bool `json:"supports_reasoning_summaries"`
	SearchTool bool `json:"supports_search_tool"`
}

// codexCatalog 是 Codex 的模型目录（model_catalog_json 指向的文件的 models 键）：实例上的每个模型一项，
// 带上下文窗口、推理档位、是否接受图片（docs/m2/01-plan.md §7.4）。birdie 的网关不提供 magpie 的
// tool_search，所以 supports_search_tool 为 false。
func codexCatalog(v Vars) (json.RawMessage, error) {
	entries := make([]codexEntry, 0, len(v.Models))
	for i, m := range v.Models {
		name := m.Name
		if name == "" {
			name = m.ID
		}
		e := codexEntry{
			Slug: m.ID, DisplayName: m.ID, Description: name + " via birdie", Instructions: codexPrompt,
			Efforts: []codexLevel{}, Shell: "unified_exec", Visibility: "list", InAPI: true, Priority: i + 1,
			ApplyPatch: "freeform", Tools: []string{}, Modalities: []string{"text"}, Tiers: []string{},
			EffectivePct: 95, Parallel: true,
		}
		e.Truncation.Mode, e.Truncation.Limit = "tokens", 10000
		for _, l := range m.Efforts {
			e.Efforts = append(e.Efforts, codexLevel{Effort: l, Description: l})
		}
		if len(m.Efforts) > 0 {
			d := m.Efforts[0]
			for _, want := range []string{"medium", "high"} {
				if slices.Contains(m.Efforts, want) {
					d = want
					break
				}
			}
			e.DefaultEffort = &d
			e.Summaries = true
		}
		if slices.Contains(m.Input, "image") {
			e.Modalities = append(e.Modalities, "image")
		}
		if m.Context > 0 {
			c := m.Context
			e.Context = &c
		}
		entries = append(entries, e)
	}
	return marshal(entries)
}
