package ui

import (
	mui "github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/components"
	"github.com/oneo-me/onevra/source/components/chart"
)

// 页面用的控件。参数只暴露 birdie 用到的；可点击的控件的 key 设在外层容器上（W14 发现第 4 条），
// key 和显示的文字无关，切换语言时状态不丢。

// Variant 是按钮的样式。
type Variant int

const (
	Primary Variant = iota
	Secondary
	Danger
	Quiet
)

// Button 是一个按钮，返回这一帧是否被点击。disabled 时点不了。name 是辅助技术读出的名字，按钮在表格的
// 每一行里重复时给出（“移除 phone”），默认是 label。
func Button(c *Context, key, label string, v Variant, disabled bool, name ...string) bool {
	clicked := false
	mui.Box(c).Key(key).Children(func() {
		var b mui.Element
		switch v {
		case Secondary:
			b = components.Button(c, label, components.ButtonSecondary)
		case Quiet:
			b = components.Button(c, label, components.ButtonGhost)
		case Danger:
			b = components.Button(c, label, components.ButtonOutline).TextColor(c.Theme().Danger)
		default:
			b = components.Button(c, label, components.ButtonPrimary)
		}
		if len(name) > 0 && name[0] != "" {
			b.Label(name[0])
		}
		b.Disabled(disabled)
		clicked = b.Clicked() && !disabled
	})
	return clicked
}

// Row 是一行，子元素按顺序排开、垂直居中。
func Row(c *Context, body func()) {
	mui.Row(c).FillWidth().AlignItems(mui.Center).Gap(c.Theme().Space(2)).Wrap().Children(body)
}

// Column 是一列。
func Column(c *Context, body func()) {
	mui.Column(c).FillWidth().Gap(c.Theme().Space(2)).Children(body)
}

// Spacer 把同一行后面的内容推到右边。
func Spacer(c *Context) { mui.Spacer(c) }

// Field 是一个带标签的输入框。password 时内容显示成圆点。
func Field(c *Context, key, label string, value *string, placeholder string, password bool) bool {
	changed := false
	mui.Column(c).Key(key).FillWidth().Gap(c.Theme().Space(1)).Children(func() {
		Muted(c, label)
		e := components.TextBox(c, value, components.TextBoxOptions{}).Label(label).Placeholder(placeholder).FillWidth()
		if password {
			e.Password()
		}
		changed = e.Changed()
	})
	return changed
}

// Check 是一个复选框，返回这一帧是否变了。
func Check(c *Context, key, label string, on *bool) bool {
	changed := false
	mui.Box(c).Key(key).Children(func() {
		changed = components.Checkbox(c, on, label).Changed()
	})
	return changed
}

// Toggle 是一个开关，返回这一帧是否变了。
func Toggle(c *Context, key, label string, on *bool) bool {
	changed := false
	mui.Box(c).Key(key).FillWidth().Children(func() {
		changed = components.Switch(c, on, label).Changed()
	})
	return changed
}

// Tone 是徽标的颜色。
type Tone int

const (
	Neutral Tone = iota
	Good
	Warn
	Bad
	Accent
)

// Badge 是一个小标签。
func Badge(c *Context, text string, tone Tone) {
	t := map[Tone]components.BadgeTone{Neutral: components.BadgeNeutral, Good: components.BadgeSuccess, Warn: components.BadgeWarning,
		Bad: components.BadgeDanger, Accent: components.BadgeAccent}[tone]
	components.Badge(c, text, components.BadgeOptions{Tone: t})
}

// Banner 是页面顶部的一条提示（离线、未授权、需要升级、出错）。
func Banner(c *Context, text string, tone Tone) {
	t := c.Theme()
	color := t.Warning
	switch tone {
	case Bad:
		color = t.Danger
	case Good:
		color = t.Success
	case Accent:
		color = t.Accent
	case Neutral:
		color = t.TextMuted
	}
	mui.Row(c).FillWidth().Padding(t.Space(2), t.Space(3)).Radius(t.Radius).Background(color.Alpha(0.12)).
		Border(1, color.Alpha(0.5)).Children(func() {
		components.Text(c, text).TextColor(t.Text)
	})
}

// Card 是一块带边框的区域。
func Card(c *Context, key string, body func()) {
	t := c.Theme()
	mui.Column(c).Key(key).FillWidth().Padding(t.Space(3)).Gap(t.Space(2)).Radius(t.Radius).
		Border(1, t.Border).Children(body)
}

// Mono 是等宽的文字（地址、key、命令）。可以选中复制。
func Mono(c *Context, text string) {
	components.Text(c, text).Font("monospace")
}

// Table 是一个表格：columns 是列标题，row 按下标画每一行的每一列。
func Table(c *Context, key string, columns []string, rows int, cell func(row, col int)) {
	cols := make([]mui.TableColumn, len(columns))
	for i, title := range columns {
		cols[i] = mui.TableColumn{Title: title}
	}
	mui.Box(c).Key(key).FillWidth().Children(func() {
		components.Table(c, nil, cols, func() {
			for r := 0; r < rows; r++ {
				components.TableRow(c, r, "", false, func(col int) { cell(r, col) })
			}
		})
	})
}

// Dialog 是一个模态对话框：title 是标题，body 是内容（自己放按钮）。open 由调用方管。
func Dialog(c *Context, key string, open *bool, title string, body func()) {
	dialog(c, key, open, title, 26, body)
}

// WideDialog 是宽一些的对话框（表格、差异）。
func WideDialog(c *Context, key string, open *bool, title string, body func()) {
	dialog(c, key, open, title, 52, body)
}

func dialog(c *Context, key string, open *bool, title string, rem float32, body func()) {
	mui.Box(c).Key(key).Children(func() {
		components.Dialog(c, open, components.DialogOptions{Label: title}, func(panel mui.Element) {
			panel.MinWidth(c.Theme().Rem(rem))
			Heading(c, title)
			body()
		})
	})
}

// Confirm 是确认对话框；返回 true 表示这一帧点了确认。
func Confirm(c *Context, key string, open *bool, title, message, confirm, cancel string) bool {
	ok := false
	mui.Box(c).Key(key).Children(func() {
		ok = components.AlertDialog(c, open, components.AlertDialogOptions{Title: title, Message: message, ConfirmLabel: confirm, CancelLabel: cancel}) == components.DialogConfirmed
	})
	return ok
}

// Secret 是“只显示一次”的密钥（docs/m2/01-plan.md §4.2）：显示明文和复制按钮，提醒关掉后不会再出现。
// 明文只在调用方的内存里，关掉时调用方清掉它。
func Secret(c *Context, key, value, copyLabel, copied, warning string, didCopy *bool) {
	t := c.Theme()
	mui.Column(c).Key(key).FillWidth().Gap(t.Space(2)).Children(func() {
		Banner(c, warning, Warn)
		mui.Row(c).FillWidth().AlignItems(mui.Center).Gap(t.Space(2)).Children(func() {
			mui.Box(c).Grow(1).MinWidth(0).Padding(t.Space(2)).Radius(t.Radius).Background(t.Surface).Children(func() {
				components.Text(c, value).Font("monospace").Selectable()
			})
			label := copyLabel
			if *didCopy {
				label = copied
			}
			if Button(c, "copy", label, Secondary, false) {
				c.WriteClipboard(value)
				*didCopy = true
			}
		})
	})
}

// Choose 是一个下拉选择：options 是显示的文字，selected 是下标。返回这一帧是否换了。
func Choose(c *Context, key, label string, selected *int, options []string) bool {
	changed := false
	mui.Column(c).Key(key).FillWidth().Gap(c.Theme().Space(1)).Children(func() {
		Muted(c, label)
		opts := make([]components.NativeSelectOption[int], len(options))
		for i, o := range options {
			opts[i] = components.NativeSelectOption[int]{Value: i, Label: o}
		}
		p := components.NativeSelect(c, selected, opts)
		p.Trigger.Label(label).FillWidth()
		changed = p.Changed()
	})
	return changed
}

// Loading 是加载中的提示。
func Loading(c *Context, text string) {
	mui.Row(c).Gap(c.Theme().Space(2)).AlignItems(mui.Center).Children(func() {
		components.Spinner(c, components.SpinnerVariant(0))
		Muted(c, text)
	})
}

// SortableList 是可以拖拽排序的一列（路由组的成员，§6.1）：拖动一行放到别处时调用 reorder(from, to)，
// to 是放下后它应在的位置（移走之前的下标）。row 画第 i 行。高度随内容。
func SortableList(c *Context, key string, n int, itemKey func(i int) string, reorder func(rows []int, to int), row func(i int)) {
	mui.Box(c).Key(key).FillWidth().Children(func() {
		s := mui.Local(c.Root(), "sortable-"+key, func() *mui.ListState { return &mui.ListState{} })
		(*s).Key = func(i int) any { return itemKey(i) }
		(*s).Reorder = reorder
		mui.List(c, *s, n, func(i int) {
			mui.Row(c).FillWidth().AlignItems(mui.Center).Padding(c.Theme().Space(1), c.Theme().Space(2)).Gap(c.Theme().Space(2)).Children(func() { row(i) })
		}).FillWidth().Height(float32(n)*c.Theme().Rem(2.75) + 4)
	})
}

// Series 是堆叠图里的一组数（按 Labels 对齐）。
type Series struct {
	ID, Label string
	Values    []float64
}

// StackedBar 是堆叠柱状图（用量，§6.1）。format 格式化轴和提示里的数。
func StackedBar(c *Context, key, label string, labels []string, series []Series, format func(float64) string) {
	mui.Box(c).Key(key).FillWidth().Children(func() {
		st := mui.Local(c.Root(), "chart-"+key, func() *chart.State { return &chart.State{Index: -1} })
		data := chart.Data{Labels: labels}
		for _, s := range series {
			data.Series = append(data.Series, chart.Series{ID: s.ID, Label: s.Label, Values: s.Values})
		}
		chart.StackedBar(c, *st, data, chart.Options{Label: label, Description: label, FormatValue: format, PlotHeight: 220, AnimationDuration: -1})
	})
}

// Tree 是一棵树（嵌套的路由组）；TreeItem 是其中一项，open 由调用方保存。
func Tree(c *Context, key string, body func()) {
	mui.Box(c).Key(key).FillWidth().Children(func() { components.Tree(c, body) })
}

// TreeItem 是树的一项，返回这一帧是否被点击（选中）。
func TreeItem(c *Context, key, label string, open *bool, selected bool, children func()) bool {
	clicked := false
	mui.Box(c).Key(key).FillWidth().Children(func() {
		clicked = components.TreeItem(c, label, open, selected, children).Clicked()
	})
	return clicked
}
