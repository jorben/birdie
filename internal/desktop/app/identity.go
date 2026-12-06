package app

import "github.com/egoist/mygo"

// releaseBundleID 是正式版的 bundle id，和 mygo.config.ts 的 identifier 相同（D33）。
const releaseBundleID = "io.github.jorben.birdie"

// Identity 是桌面端这次运行的身份。正式版和 dev 构建的每一项都不同，所以日常开发碰不到
// 正式版的数据目录、单实例锁、钥匙串和本地 Daemon（D33、docs/m2/01-plan.md §2）。
type Identity struct {
	Dev bool
	// Name 是 MyGo 的应用名：单实例锁按它区分（RequestSingleInstanceLock），也是窗口标题。
	// dev 构建叫 "birdie Dev"，和 mygo dev 给的名字一样；go run、go build 没有配置，由 Run 设上。
	Name string
	// BundleID 是钥匙串的 service（W3 显式指定，不随运行方式变）。
	BundleID string
	// Service 是本地 Daemon 的用户级服务名（W4）。
	Service string
	// Listen、AdminListen 是本地 Daemon 默认的推理端口和管理端口（W4）。
	Listen, AdminListen int
	// KeySuffix 加在桌面端签发的 API Key 名字后面（docs/m2/01-plan.md §7.3）。
	KeySuffix string
}

// IdentityFor 是正式版（dev 为 false）或 dev 构建的身份。
func IdentityFor(dev bool) Identity {
	if dev {
		return Identity{
			Dev: true, Name: "birdie Dev", BundleID: releaseBundleID + ".dev",
			Service: releaseBundleID + ".dev.daemon", Listen: 3535, AdminListen: 3536, KeySuffix: "-dev",
		}
	}
	return Identity{
		Name: "birdie", BundleID: releaseBundleID,
		Service: releaseBundleID + ".daemon", Listen: 3525, AdminListen: 3526,
	}
}

// Current 是这次运行的身份：mygo build 编出的是正式版，go run、go build、go test、mygo dev 是 dev 构建
// （mygo.IsDev；MYGO_ENV=production 让任何构建按正式版运行）。
func Current() Identity { return IdentityFor(mygo.IsDev()) }
