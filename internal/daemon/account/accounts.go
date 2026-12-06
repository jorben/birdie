package account

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/jorben/birdie/internal/daemon/store"
	"github.com/jorben/birdie/internal/x/atomicfile"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/plugin"
	"github.com/jorben/birdie/pkg/plugin/decl"
)

// Account 是 accounts.json 里的一个订阅账号。凭证（插件的 Data）和密文设置以 enc:v1: 存储。
type Account struct {
	ID                string         `json:"id"`
	Plugin            string         `json:"plugin"`
	Subject           string         `json:"subject"`
	Display           string         `json:"display"`
	Sealed            string         `json:"credential"`
	RefreshAfter      time.Time      `json:"refreshAfter,omitzero"`
	Settings          map[string]any `json:"settings,omitempty"`
	Status            string         `json:"status"`
	StatusMessage     string         `json:"statusMessage,omitempty"`
	Models            []string       `json:"models"`
	ModelsError       string         `json:"modelsError,omitempty"`
	ModelsRefreshedAt time.Time      `json:"modelsRefreshedAt,omitzero"`
	Revision          int64          `json:"revision"`
	CreatedAt         time.Time      `json:"createdAt"`
	UpdatedAt         time.Time      `json:"updatedAt"`

	data []byte // 解密后的凭证
	gen  int64  // 凭证换过几次（串行刷新用）
}

type accountsFile struct {
	Version  int        `json:"version"`
	Accounts []*Account `json:"accounts"`
}

func (a *Account) clone() *Account {
	c := *a
	c.Settings = cloneMap(a.Settings)
	c.Models = slices.Clone(a.Models)
	return &c
}

func cloneMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// loadAccounts 读 accounts.json。凭证解不开（secret.key 换过）时账号变成 needs-reauth，原密文保留，
// 重新授权时才覆盖（docs/m1/01-plan.md §4.4）。
func (m *Manager) loadAccounts() error {
	var f accountsFile
	if _, err := store.ReadJSON(m.path(AccountsFile), &f); err != nil {
		return fmt.Errorf("accounts: %w", err)
	}
	for _, a := range f.Accounts {
		if a == nil || a.ID == "" {
			continue
		}
		if a.Models == nil {
			a.Models = []string{}
		}
		b, err := m.o.Sealer.Open(a.Sealed)
		if err != nil {
			a.Status, a.StatusMessage = api.AccountNeedsReauth, "the stored credential can't be decrypted (secret.key changed?); authorize again"
			m.log.Warn("account credential can't be decrypted; authorize it again", "account", a.ID, "plugin", a.Plugin)
		} else {
			a.data = b
		}
		m.accounts = append(m.accounts, a)
	}
	return nil
}

// save 写 accounts.json；调用方持有锁。失败时调用方不改内存状态。
func (m *Manager) save(accounts []*Account) error {
	if err := store.WriteJSON(m.path(AccountsFile), accountsFile{Version: store.FormatVersion, Accounts: accounts}, 0o600, atomicfile.Generational); err != nil {
		return err
	}
	m.accounts = accounts
	return nil
}

func (m *Manager) findAccount(id string) int {
	return slices.IndexFunc(m.accounts, func(a *Account) bool { return a.ID == id })
}

// replace 把 accounts 里 id 为 a.ID 的换成 a 并写盘；调用方持有锁。
func (m *Manager) replace(a *Account) error {
	i := m.findAccount(a.ID)
	if i < 0 {
		return errf(404, api.CodeNotFound, "account not found: %s", a.ID)
	}
	accounts := slices.Clone(m.accounts)
	accounts[i] = a
	return m.save(accounts)
}

func (m *Manager) settingsDecl(pluginID string) []decl.Setting {
	if e, ok := m.entries[pluginID]; ok && e.p != nil {
		return e.info.Settings
	}
	return nil
}

func (m *Manager) accountView(a *Account) api.Account {
	v := api.Account{ID: a.ID, Plugin: a.Plugin, Display: a.Display, Status: a.Status, StatusMessage: a.StatusMessage,
		Settings: map[string]any{}, Models: slices.Clone(a.Models), ModelsError: a.ModelsError, RefreshAfter: a.RefreshAfter,
		Revision: a.Revision, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt}
	if v.Models == nil {
		v.Models = []string{}
	}
	if v.Display == "" {
		v.Display = a.Subject
	}
	secret := map[string]bool{}
	for _, s := range m.settingsDecl(a.Plugin) {
		if s.Type == decl.SettingSecret {
			secret[s.Key] = true
		}
	}
	for k, val := range a.Settings {
		if s, ok := val.(string); secret[k] || (ok && store.IsSealed(s)) {
			v.SecretsSet = append(v.SecretsSet, k)
			continue
		}
		v.Settings[k] = val
	}
	sort.Strings(v.SecretsSet)
	return v
}

// Accounts 列出全部订阅账号（不含凭证）。
func (m *Manager) Accounts() []api.Account {
	out := []api.Account{}
	if m == nil {
		return out
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.accounts {
		out = append(out, m.accountView(a))
	}
	return out
}

// Account 返回一个账号。
func (m *Manager) Account(id string) (api.Account, error) {
	if m == nil {
		return api.Account{}, errf(404, api.CodeNotFound, "account not found: %s", id)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if i := m.findAccount(id); i >= 0 {
		return m.accountView(m.accounts[i]), nil
	}
	return api.Account{}, errf(404, api.CodeNotFound, "account not found: %s", id)
}

// DeleteAccount 删除账号。
func (m *Manager) DeleteAccount(id string) error {
	if m == nil {
		return errf(404, api.CodeNotFound, "account not found: %s", id)
	}
	m.mu.Lock()
	i := m.findAccount(id)
	if i < 0 {
		m.mu.Unlock()
		return errf(404, api.CodeNotFound, "account not found: %s", id)
	}
	a := m.accounts[i]
	if err := m.save(slices.Delete(slices.Clone(m.accounts), i, i+1)); err != nil {
		m.mu.Unlock()
		return err
	}
	m.mu.Unlock()
	m.log.Info("account deleted", "account", id, "plugin", a.Plugin)
	m.changed("accounts")
	m.o.Publish(api.EventAccountChanged, api.AccountChanged{Account: id, Plugin: a.Plugin, Status: "deleted"})
	return nil
}

// SetSettings 按插件声明的 schema 校验并保存账号设置（PUT 整体替换；密文字段不出现时保留原值，
// 写 null 时清除）。revision 必须等于当前值。
func (m *Manager) SetSettings(id string, req api.AccountSettings) (api.Account, error) {
	if m == nil {
		return api.Account{}, errf(404, api.CodeNotFound, "account not found: %s", id)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.findAccount(id)
	if i < 0 {
		return api.Account{}, errf(404, api.CodeNotFound, "account not found: %s", id)
	}
	old := m.accounts[i]
	if req.Revision != old.Revision {
		return api.Account{}, errf(409, api.CodeRevisionConflict, "account %s has revision %d, the request has %d", id, old.Revision, req.Revision)
	}
	schema := m.settingsDecl(old.Plugin)
	if schema == nil && len(req.Settings) > 0 {
		return api.Account{}, errf(409, api.CodePluginUnconfirmed, "plugin %s isn't loaded, so its settings can't be checked", old.Plugin)
	}
	next := map[string]any{}
	known := map[string]decl.Setting{}
	for _, s := range schema {
		known[s.Key] = s
	}
	for k, v := range req.Settings {
		s, ok := known[k]
		if !ok {
			return api.Account{}, errf(400, api.CodeInvalidArgument, "plugin %s has no setting %q", old.Plugin, k)
		}
		if v == nil {
			continue // null：清除
		}
		val, err := checkSetting(s, v)
		if err != nil {
			return api.Account{}, errf(400, api.CodeInvalidArgument, "setting %q: %v", k, err)
		}
		if s.Type == decl.SettingSecret {
			val = m.o.Sealer.Seal([]byte(val.(string)))
		}
		next[k] = val
	}
	for _, s := range schema {
		if _, sent := req.Settings[s.Key]; s.Type == decl.SettingSecret && !sent {
			if prev, ok := old.Settings[s.Key]; ok {
				next[s.Key] = prev
			}
		}
		if _, ok := next[s.Key]; s.Required && !ok && s.Default == nil {
			return api.Account{}, errf(400, api.CodeInvalidArgument, "setting %q is required", s.Key)
		}
	}
	a := old.clone()
	a.data, a.gen = old.data, old.gen
	a.Settings = next
	a.Revision++
	a.UpdatedAt = m.o.Now().UTC().Truncate(time.Second)
	if err := m.replace(a); err != nil {
		return api.Account{}, err
	}
	m.changed("accounts")
	return m.accountView(a), nil
}

func checkSetting(s decl.Setting, v any) (any, error) {
	switch s.Type {
	case decl.SettingString, decl.SettingSecret:
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("want a string")
		}
		return str, nil
	case decl.SettingBool:
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("want true or false")
		}
		return b, nil
	case decl.SettingNumber:
		var n float64
		switch x := v.(type) {
		case float64:
			n = x
		case json.Number:
			f, err := x.Float64()
			if err != nil {
				return nil, fmt.Errorf("want a number")
			}
			n = f
		default:
			return nil, fmt.Errorf("want a number")
		}
		if (s.Min != nil && n < *s.Min) || (s.Max != nil && n > *s.Max) {
			return nil, fmt.Errorf("%v is out of range", n)
		}
		return n, nil
	case decl.SettingEnum:
		str, ok := v.(string)
		if !ok || !slices.Contains(s.Options, str) {
			return nil, fmt.Errorf("want one of %v", s.Options)
		}
		return str, nil
	}
	return nil, fmt.Errorf("unknown setting type %q", s.Type)
}

// settings 是 Host.Settings 的值：密文解开、没设的取默认值。
func (m *Manager) settings(accountID string) plugin.Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := plugin.Settings{}
	i := m.findAccount(accountID)
	if i < 0 {
		return out
	}
	a := m.accounts[i]
	for _, s := range m.settingsDecl(a.Plugin) {
		if s.Default != nil {
			out[s.Key] = s.Default
		}
	}
	for k, v := range a.Settings {
		if str, ok := v.(string); ok && store.IsSealed(str) {
			b, err := m.o.Sealer.Open(str)
			if err != nil {
				continue
			}
			v = string(b)
		}
		out[k] = v
	}
	return out
}

// credential 是交给插件的凭证，Account 由宿主填好；调用方持有锁。
func credential(a *Account) plugin.Credential {
	return plugin.Credential{Account: a.ID, Subject: a.Subject, Display: a.Display, Data: slices.Clone(a.data), RefreshAfter: a.RefreshAfter}
}

// setStatus 改账号状态并写盘（只在状态真的变了时）；调用方持有锁。
func (m *Manager) setStatus(id, status, msg string) bool {
	i := m.findAccount(id)
	if i < 0 {
		return false
	}
	old := m.accounts[i]
	if old.Status == status && old.StatusMessage == msg {
		return false
	}
	a := old.clone()
	a.data, a.gen = old.data, old.gen
	a.Status, a.StatusMessage = status, msg
	a.UpdatedAt = m.o.Now().UTC().Truncate(time.Second)
	if err := m.replace(a); err != nil {
		m.log.Error("accounts.json not written after a status change", "account", id, "err", err)
		return false
	}
	return true
}

func (m *Manager) markStatus(id, status, msg string) {
	m.mu.Lock()
	changed := m.setStatus(id, status, msg)
	var pluginID string
	if i := m.findAccount(id); i >= 0 {
		pluginID = m.accounts[i].Plugin
	}
	m.mu.Unlock()
	if changed {
		m.log.Warn("account status changed", "account", id, "plugin", pluginID, "status", status, "message", msg)
		m.o.Publish(api.EventAccountChanged, api.AccountChanged{Account: id, Plugin: pluginID, Status: status, Error: msg})
	}
}

func (m *Manager) markError(id, msg string) { m.markStatus(id, api.AccountError, msg) }
