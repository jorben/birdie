package pages

import (
	"context"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/jorben/birdie/internal/desktop/locales"
	dui "github.com/jorben/birdie/internal/desktop/ui"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
)

// groupsPage 是路由组页（§6.1）：树形展示嵌套；成员拖拽排序；策略（order / rotate / smart）；
// auto/* 只读。
type groupsPage struct {
	list   loader[[]api.Group]
	models loader[[]api.Model]
	act    action

	open     map[string]bool // 树里展开的组
	selected string          // 正在看的组 id（自动发现组是 "auto/<model>"）

	// 编辑中的组
	editFrom int64 // 表单来自哪个 revision；-1 表示没有表单
	editID   string
	members  []string
	routing  int
	addModel int
	conflict bool

	creating bool
	newID    string
	newFirst int
	deleting bool
}

var routings = []string{"order", "rotate", "smart"}

func (p *groupsPage) invalidate() { p.list.invalidate(); p.models.invalidate() }

func groupRef(g api.Group) string {
	if g.Auto {
		return "auto/" + g.ID
	}
	return "group/" + g.ID
}

func (p *groupsPage) find(ref string) (api.Group, bool) {
	for _, g := range p.list.data {
		if groupRef(g) == ref {
			return g, true
		}
	}
	return api.Group{}, false
}

func (p *groupsPage) view(c *ui.Context, m locales.Messages, b Backend) {
	ro := !online(b)
	p.list.need(b, func(ctx context.Context, cl *client.Client) ([]api.Group, error) { return cl.Groups(ctx) })
	p.models.need(b, func(ctx context.Context, cl *client.Client) ([]api.Model, error) { return cl.Models(ctx) })
	if p.open == nil {
		p.open = map[string]bool{}
	}
	dui.Row(c, func() {
		dui.Muted(c, m.GroupsIntro())
		dui.Spacer(c)
		if dui.Button(c, "new", m.GroupsNew(), dui.Primary, ro) {
			p.creating, p.newID, p.act = true, "", action{}
		}
	})
	if p.act.err != nil && !isConflict(p.act.err) {
		dui.Banner(c, errorText(m, c.Locale(), p.act.err), dui.Bad)
	}
	if p.act.done != "" {
		dui.Banner(c, p.act.done, dui.Good)
	}
	if !p.list.have {
		if p.list.err != nil {
			dui.Banner(c, errorText(m, c.Locale(), p.list.err), dui.Bad)
		} else {
			dui.Loading(c, m.Loading())
		}
		return
	}
	if len(p.list.data) == 0 {
		dui.Muted(c, m.GroupsEmpty())
	}
	dui.Tree(c, "tree", func() {
		for _, g := range p.list.data {
			p.node(c, m, g, nil)
		}
	})
	if g, ok := p.find(p.selected); ok {
		p.editor(c, m, b, g, ro)
	}
	if p.creating {
		dui.Dialog(c, "create", &p.creating, m.GroupsNew(), func() {
			dui.Field(c, "id", m.GroupsID(), &p.newID, "coding", false)
			// 组至少有一个成员：先选第一个，之后在编辑里加
			var models []string
			if p.models.have {
				for _, x := range p.models.data {
					models = append(models, x.ID)
				}
			}
			if len(models) == 0 {
				dui.Muted(c, m.ModelsEmpty())
			} else {
				p.newFirst = min(p.newFirst, len(models)-1)
				dui.Choose(c, "first", m.GroupsFirstMember(), &p.newFirst, models)
			}
			if p.act.err != nil {
				dui.Banner(c, errorText(m, c.Locale(), p.act.err), dui.Bad)
			}
			dui.Row(c, func() {
				dui.Spacer(c)
				if dui.Button(c, "cancel", m.Cancel(), dui.Secondary, false) {
					p.creating = false
				}
				id := strings.TrimSpace(p.newID)
				if dui.Button(c, "create", m.Create(), dui.Primary, id == "" || len(models) == 0 || ro || p.act.busy) {
					first := models[p.newFirst]
					p.act.run(b, func(ctx context.Context, cl *client.Client) error {
						_, err := cl.CreateGroup(ctx, api.GroupSpec{ID: id, Members: []string{first}, Routing: "order"})
						return err
					}, func() {
						p.creating, p.selected, p.editFrom = false, "group/"+id, -1
						p.list.invalidate()
					})
				}
			})
		})
	}
}

// node 画树的一项：组的成员是它的子项，成员是 group/<id> 时再展开那个组（path 防止环）。
func (p *groupsPage) node(c *ui.Context, m locales.Messages, g api.Group, path []string) {
	ref := groupRef(g)
	key := strings.Join(append(path, ref), ">")
	open, seen := p.open[key]
	if !seen && len(path) > 0 {
		open = true // 嵌套的组默认展开：看得到整棵树
	}
	label := ref
	if g.Name != "" && g.Name != g.ID && g.Name != ref {
		label += " — " + g.Name
	}
	if dui.TreeItem(c, key, label, &open, p.selected == ref && len(path) == 0, func() {
		for _, member := range g.Members {
			if strings.HasPrefix(member, "group/") && !slices.Contains(path, member) && member != ref {
				if sub, ok := p.find(member); ok {
					p.node(c, m, sub, append(path, ref))
					continue
				}
			}
			mk := key + ">" + member
			closed := false
			text := member
			if slices.Contains(g.Missing, member) {
				text += " — " + m.GroupsMissing()
			}
			dui.TreeItem(c, mk, text, &closed, false, nil)
		}
	}) {
		// 点一个组：选中它，同时展开看成员
		p.selected = ref
		p.editFrom = -1
		open = true
	}
	p.open[key] = open
}

func (p *groupsPage) editor(c *ui.Context, m locales.Messages, b Backend, g api.Group, ro bool) {
	if g.Auto {
		dui.Card(c, "auto-"+g.ID, func() {
			dui.Heading(c, groupRef(g))
			dui.Muted(c, m.GroupsAutoReadOnly())
			for _, member := range g.Members {
				dui.Mono(c, member)
			}
		})
		return
	}
	if p.editFrom != g.Revision || p.editID != g.ID {
		p.editFrom, p.editID = g.Revision, g.ID
		p.members = slices.Clone(g.Members)
		p.routing = max(0, slices.Index(routings, g.Routing))
	}
	dui.Card(c, "edit-"+g.ID, func() {
		dui.Row(c, func() {
			dui.Heading(c, groupRef(g))
			dui.Spacer(c)
			if dui.Button(c, "delete", m.Delete(), dui.Danger, ro, m.ActionOn(m.Delete(), groupRef(g))) {
				p.deleting = true
			}
		})
		if p.conflict {
			dui.Banner(c, m.ConflictReloaded(), dui.Warn)
		}
		dui.Choice(c, m.GroupsRouting(), &p.routing, m.GroupsRoutingOrder(), m.GroupsRoutingRotate(), m.GroupsRoutingSmart())
		dui.Muted(c, m.GroupsMembersHint())
		dui.SortableList(c, "members", len(p.members), func(i int) string { return p.members[i] }, func(rows []int, to int) {
			p.members = moveRows(p.members, rows, to)
		}, func(i int) {
			dui.Mono(c, p.members[i])
			dui.Spacer(c)
			if dui.Button(c, "up-"+p.members[i], "↑", dui.Quiet, i == 0, m.GroupsMoveUp(p.members[i])) {
				p.members = moveRows(p.members, []int{i}, i-1)
			}
			if dui.Button(c, "down-"+p.members[i], "↓", dui.Quiet, i == len(p.members)-1, m.GroupsMoveDown(p.members[i])) {
				p.members = moveRows(p.members, []int{i}, i+2)
			}
			if dui.Button(c, "remove-"+p.members[i], "×", dui.Quiet, false, m.ActionOn(m.DevicesRemove(), p.members[i])) {
				p.members = slices.Delete(slices.Clone(p.members), i, i+1)
			}
		})
		// 加成员：实例上的模型和别的组
		var options []string
		if p.models.have {
			for _, x := range p.models.data {
				if x.ID != groupRef(g) && !slices.Contains(p.members, x.ID) {
					options = append(options, x.ID)
				}
			}
		}
		if len(options) > 0 {
			p.addModel = min(p.addModel, len(options)-1)
			dui.Row(c, func() {
				dui.Choose(c, "add-member", m.GroupsAddMember(), &p.addModel, options)
				if dui.Button(c, "add", m.GroupsAdd(), dui.Secondary, false) {
					p.members = append(slices.Clone(p.members), options[p.addModel])
				}
			})
		}
		dirty := !slices.Equal(p.members, g.Members) || routings[p.routing] != g.Routing
		dui.Row(c, func() {
			dui.Spacer(c)
			if dui.Button(c, "reset", m.GroupsReset(), dui.Secondary, !dirty) {
				p.editFrom = -1
			}
			if dui.Button(c, "save", m.Save(), dui.Primary, ro || !dirty || p.act.busy) {
				spec := api.GroupSpec{ID: g.ID, Name: g.Name, Note: g.Note, Members: slices.Clone(p.members), Routing: routings[p.routing], Revision: g.Revision}
				p.act.run(b, func(ctx context.Context, cl *client.Client) error {
					_, err := cl.UpdateGroup(ctx, g.ID, spec)
					if isConflict(err) {
						b.Post(func() { p.conflict = true; p.list.invalidate() })
					}
					return err
				}, func() {
					p.conflict = false
					p.act.done = m.Saved()
					p.list.invalidate()
				})
			}
		})
	})
	if dui.Confirm(c, "delete-confirm", &p.deleting, m.GroupsDeleteTitle(groupRef(g)), m.GroupsDeleteMessage(), m.Delete(), m.Cancel()) {
		id := g.ID
		p.act.run(b, func(ctx context.Context, cl *client.Client) error { return cl.DeleteGroup(ctx, id) }, func() {
			p.selected = ""
			p.list.invalidate()
		})
	}
}

// moveRows 把 rows 这几行挪到 to（挪走之前的下标）之前，和 MyGo 的 ListState.Reorder 同一个约定。
func moveRows(items []string, rows []int, to int) []string {
	var moved, rest []string
	at := -1
	for i, it := range items {
		if i == to {
			at = len(rest)
		}
		if slices.Contains(rows, i) {
			moved = append(moved, it)
		} else {
			rest = append(rest, it)
		}
	}
	if at < 0 {
		at = len(rest)
	}
	return slices.Insert(rest, at, moved...)
}
