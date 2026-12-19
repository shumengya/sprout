//go:build !windows

package platform

import "path/filepath"

func WorkspaceRoots() ([]string, error) {
	return []string{string(filepath.Separator)}, nil
}
