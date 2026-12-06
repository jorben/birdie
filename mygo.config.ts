// MyGo 的应用配置（docs/m2/01-plan.md §2、§8）。只有 mygo dev、mygo build、mygo generate 读它，
// 由 Node.js 22.6 以上（去掉类型后直接执行）或 Bun 执行；go build、go test 不需要。
// 导出普通对象，不 import mygo-cli：仓库里没有 package.json。字段说明见 MyGo 的 docs/configuration.md。
//
// 正式版和 dev 构建用 MyGo 自己的区分：mygo dev 的应用自动叫 "birdie Dev"、标识是
// io.github.jorben.birdie.dev（D33）；桌面端运行时按 mygo.IsDev() 决定其余的（internal/desktop/app）。
//
// 发版（.github/workflows/release.yml）之前先把各平台的纯净版 birdied 编进 resources/<os>-<arch>/bin/
// （scripts/bundle-birdied.sh），MyGo 只把目标平台的那一份装进包里，和应用一起签名。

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
  // 自动更新（§8）。私钥只在 CI secret MYGO_UPDATER_PRIVATE_KEY 里（另有离线备份）；公钥对应它。
  // 和系统的代码签名无关：Windows 不签名也照常能更新。
  updates: { publicKey: "fJ4hWWxwll+q+0Vp+GJcF6oS/AIG5gJ41yHnkGfuGO8=", github: "jorben/birdie" },
  macos: {
    // 本机构建 ad hoc 签名；发版 workflow 导入 Developer ID 证书后设置这两个变量（照 litemd）
    signingIdentity: process.env.MACOS_SIGNING_IDENTITY || "-",
    ...(process.env.NOTARY_KEYCHAIN ? { notarize: { keychainProfile: "notary", keychain: process.env.NOTARY_KEYCHAIN } } : {}),
  },
  windows: {
    // 卸载时先还原 Agent、卸载本地 Daemon（birdie.exe --uninstall-cleanup，§5.6）
    installerInclude: "packaging/windows/installer.nsh",
  },
  linux: {
    comment: "Local LLM gateway for coding agents",
    categories: ["Development"],
    // 原生界面，不需要 WebKitGTK。libsecret 存管理 header（没有时退回 0600 文件，§4.3）；
    // 推荐装 fonts-noto-cjk 和 AppIndicator（托盘），包格式表达不了“推荐”，写在安装文档里
    webview: false,
    depends: ["libsecret-1-0"],
    // .tar.gz 加 install.sh 总会生成（能自动更新）；包管理器装的由包管理器升级
    formats: ["deb", "rpm"],
  },
};

export default config;
