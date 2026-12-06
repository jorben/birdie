// MyGo 的应用配置（docs/m2/01-plan.md §2、§8）。只有 mygo dev、mygo build、mygo generate 读它，
// 由 Node.js 22.6 以上（去掉类型后直接执行）或 Bun 执行；go build、go test 不需要。
// 导出普通对象，不 import mygo-cli：仓库里没有 package.json。字段说明见 MyGo 的 docs/configuration.md。
//
// 正式版和 dev 构建用 MyGo 自己的区分：mygo dev 的应用自动叫 "birdie Dev"、标识是
// io.github.jorben.birdie.dev（D33）；桌面端运行时按 mygo.IsDev() 决定其余的（internal/desktop/app）。
// 发版要的部分（更新公钥、签名身份、公证）在 W11 加入。

const config = {
  name: "birdie",
  slug: "birdie",
  identifier: "io.github.jorben.birdie",
  // 发版 workflow 从 tag 算出（v0.2.0 → 0.2.0）；本机构建是 0.0.0-dev
  version: process.env.BIRDIE_VERSION || "0.0.0-dev",
  copyright: "© 2026 jorben",
  main: "./cmd/birdie-desktop",
  // 默认的 build/ 留给 Dockerfile（docs/architecture.md §7）
  out: "dist",
  i18n: { dir: "internal/desktop/locales", source: "en" },
};

export default config;
