package main

import (
	"bufio"
	"bytes"
	"fmt"
	"regexp"
	"strings"
)

// 构建前检查（docs/m1/01-plan.md §9.3、docs/architecture.md §2.4 的约束表）。

var semver = regexp.MustCompile(`^v\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`)

// checkBirdieVersion：用的 birdie 必须是 --birdie 要的那个。插件的 go.mod 可以 require 更新的主
// module，Go 的最小版本选择会悄悄换成它，这样编出来的就不是用户以为的版本。
func checkBirdieVersion(dir string, o options, isLocal bool, mods map[string]module) error {
	m, ok := mods[mainModule]
	if !ok {
		return fmt.Errorf("%s is not in the build (internal error)", mainModule)
	}
	if isLocal {
		if m.Replace == nil {
			return fmt.Errorf("%s is not replaced by the local checkout (internal error)", mainModule)
		}
		return nil
	}
	if !semver.MatchString(o.birdie) || m.Version == o.birdie {
		return nil // latest、分支名：用解析出来的
	}
	who := requirers(dir, mainModule, m.Version)
	return fmt.Errorf("--birdie %s was asked for, but %s requires %s@%s, so the build would use that; build with --birdie %s, or use a version of the plugin made for %s",
		o.birdie, strings.Join(who, ", "), mainModule, m.Version, m.Version, o.birdie)
}

// requirers 是 go mod graph 里 require 了 path@version 的模块。
func requirers(dir, path, version string) []string {
	edges, err := graph(dir)
	if err != nil {
		return []string{"a dependency"}
	}
	var out []string
	for _, e := range edges {
		if e.toPath == path && e.toVersion == version {
			out = append(out, e.from)
		}
	}
	if len(out) == 0 {
		out = []string{"a dependency"}
	}
	return out
}

type edge struct {
	from                  string // path@version
	fromPath, fromVersion string
	toPath, toVersion     string
}

func graph(dir string) ([]edge, error) {
	b, err := goCmd(dir, "mod", "graph")
	if err != nil {
		return nil, err
	}
	var out []edge
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != 2 {
			continue
		}
		var e edge
		e.from = f[0]
		e.fromPath, e.fromVersion, _ = strings.Cut(f[0], "@")
		e.toPath, e.toVersion, _ = strings.Cut(f[1], "@")
		out = append(out, e)
	}
	return out, nil
}

// checkImports：插件只能依赖 pkg/plugin，不能 import 主 module 的任何包（D23）。看的是包的
// 依赖图：模块之间的 require 不会把代码编进来，import 才会。
func checkImports(dir string, plugins []pluginSpec) error {
	var bad []string
	for _, p := range plugins {
		b, err := goCmd(dir, "list", "-deps", "-f", "{{.ImportPath}}\t{{with .Module}}{{.Path}}{{end}}", p.Module)
		if err != nil {
			return fmt.Errorf("plugin %s: %w (the plugin's package must be at the root of its module)", p.Module, err)
		}
		sc := bufio.NewScanner(bytes.NewReader(b))
		for sc.Scan() {
			pkg, mod, _ := strings.Cut(sc.Text(), "\t")
			if mod == mainModule {
				bad = append(bad, fmt.Sprintf("%s imports %s", p.Module, pkg))
			}
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("a plugin may depend on %s only, not on the rest of birdie:\n  %s", pluginModule, strings.Join(bad, "\n  "))
	}
	return nil
}

// majorMinor 是 v0.1.3 的 v0.1。
func majorMinor(v string) string {
	v, _, _ = strings.Cut(v, "-")
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 2 {
		return v
	}
	return parts[0] + "." + parts[1]
}

// checkPluginAPI：v0 阶段插件要求的 pkg/plugin 次版本必须和 birdie 所用的一致（docs/architecture.md
// §2.4 的约束表）。v0 不承诺兼容，次版本不同时接口可能已经变了。
func checkPluginAPI(dir string, plugins []pluginSpec) error {
	if len(plugins) == 0 {
		return nil
	}
	edges, err := graph(dir)
	if err != nil {
		return err
	}
	mods, err := listModules(dir, mainModule)
	if err != nil {
		return err
	}
	selected := mods[mainModule].Version
	isPlugin := map[string]bool{}
	for _, p := range plugins {
		isPlugin[p.Module] = true
	}
	// 只算被选中的主 module 版本的 require（图里可能有它的多个版本）和插件自己的 require
	birdieWants := ""
	pluginWants := map[string]string{}
	for _, e := range edges {
		if e.toPath != pluginModule {
			continue
		}
		switch {
		case e.fromPath == mainModule && e.fromVersion == selected:
			birdieWants = e.toVersion
		case isPlugin[e.fromPath]:
			pluginWants[e.fromPath] = e.toVersion
		}
	}
	if birdieWants == "" {
		return fmt.Errorf("this birdie doesn't require %s; it predates plugins", pluginModule)
	}
	var bad []string
	for _, p := range plugins {
		want, ok := pluginWants[p.Module]
		if !ok {
			continue // 不直接 require pkg/plugin（checkImports 会发现它根本没用）
		}
		if majorMinor(want) != majorMinor(birdieWants) {
			bad = append(bad, fmt.Sprintf("%s is written for %s@%s; this birdie uses %s", p.Module, pluginModule, want, birdieWants))
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("plugin interface versions don't match (before v1 a different minor version may be incompatible):\n  %s", strings.Join(bad, "\n  "))
	}
	return nil
}
