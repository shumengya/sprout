//go:build !windows

package platform

import "errors"

func ServeAutostart(dir, action string) (string, error) {
	const msg = "登录自启目前仅支持 Windows"
	if action == "status" {
		return msg, nil
	}
	return "", errors.New(msg)
}
