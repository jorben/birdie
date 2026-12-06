package locales

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// 每种语言都翻译了全部文案。mygo i18n check 只把缺的翻译当警告（界面上会显示英文），这里当错误。
func TestEveryLanguageHasEveryMessage(t *testing.T) {
	keys := func(file string) map[string]bool {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		out := map[string]bool{}
		for k := range m {
			if !strings.HasPrefix(k, "@") {
				out[k] = true
			}
		}
		return out
	}
	source := keys("en.json")
	for _, file := range []string{"zh-Hans.json"} {
		got := keys(file)
		for k := range source {
			if !got[k] && !strings.HasPrefix(k, "mygo.") && !strings.HasPrefix(k, "onevra.") {
				t.Errorf("%s 缺少 %q", file, k)
			}
		}
	}
}

// 生成的函数和 JSON 一致：改了 JSON 忘了 mygo generate 时，In("zh-Hans") 仍会说出新的文字，
// 但新增的键没有函数；这里抽查一条，CI 另有 mygo generate 后 git diff 的检查。
func TestGenerated(t *testing.T) {
	if got := In("zh-Hans").NavSettings(); got != "设置" {
		t.Fatalf("NavSettings in zh-Hans = %q", got)
	}
	if got := In("en").TrayQuit("birdie"); got != "Quit birdie" {
		t.Fatalf("TrayQuit in en = %q", got)
	}
}
