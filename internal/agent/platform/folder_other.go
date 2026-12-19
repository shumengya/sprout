//go:build !windows

package platform

// 没有原生选择器时，WebUI 使用服务端目录浏览。
var PickFolder func(string, <-chan struct{}) (string, error)
