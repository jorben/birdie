package app

import (
	"encoding/json"
	"errors"
	"io/fs"

	"github.com/jorben/birdie/internal/desktop/pages"
	"github.com/jorben/birdie/internal/x/atomicfile"
)

// prefs 是 prefs.json：界面偏好（docs/m2/01-plan.md §4.3）。语言不在这里：mygo.App.SetLocale
// 自己记住选择（macOS 在应用的 defaults 里，Windows、Linux 在数据目录的 locale 文件里）。
// 托盘行为、接收预发布版本等在用到它们的工作包加入。
type prefs struct {
	Version int    `json:"version"`
	Theme   string `json:"theme,omitempty"` // system、light、dark
	Page    string `json:"page,omitempty"`  // 上次打开的页面（pages.Page.ID）
	// WizardDone：首次运行向导走完了（只记这一条；每一步的结果在 Daemon 和 Agent 配置里，§6.2）
	WizardDone bool `json:"wizardDone,omitempty"`
	// Proxy 是本地 Daemon 的出站代理（写进服务定义，§5.7）。可能带用户名和密码：文件是 0600
	Proxy string `json:"proxy,omitempty"`
	// Prereleases：接收预发布版本（§8）
	Prereleases bool `json:"prereleases,omitempty"`
}

func (p prefs) proxyEnv() []string { return proxyEnv(p.Proxy) }

const prefsVersion = 1

func validPrefs(b []byte) bool {
	var p prefs
	return json.Unmarshal(b, &p) == nil && p.Version >= 1
}

// loadPrefs 读 prefs.json。不存在时是默认值；读不出来时也用默认值，但返回错误让调用方记日志。
// 偏好坏了不影响别的东西，用户再改一次就会写回一份好的。
func loadPrefs(path string) (prefs, error) {
	b, err := atomicfile.Read(path, validPrefs)
	if errors.Is(err, fs.ErrNotExist) {
		return prefs{Version: prefsVersion}, nil
	}
	if err != nil {
		return prefs{Version: prefsVersion}, err
	}
	var p prefs
	_ = json.Unmarshal(b, &p) // validPrefs 已经解析过
	return p, nil
}

func savePrefs(path string, p prefs) error {
	p.Version = prefsVersion
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(path, append(b, '\n'), 0o600, validPrefs, atomicfile.Generational)
}

var themeNames = map[pages.Theme]string{pages.ThemeSystem: "system", pages.ThemeLight: "light", pages.ThemeDark: "dark"}

func (p prefs) theme() pages.Theme {
	for t, s := range themeNames {
		if s == p.Theme {
			return t
		}
	}
	return pages.ThemeSystem
}

func (p prefs) page() pages.Page {
	if pg, ok := pages.PageByID(p.Page); ok {
		return pg
	}
	return pages.Agents
}
