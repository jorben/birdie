// Package daemon 下放只给 birdied 用的代码：网关、provider、认证、存储、管理 API 等。
//
// 规则：internal/daemon 下的包不能 import internal/desktop，由 internal/deptest 守住。
package daemon
