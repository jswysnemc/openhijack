//go:build windows

package hosts

import (
	"os"
	"path/filepath"
)

func defaultHostsFilePath() string {
	if root := os.Getenv("SystemRoot"); root != "" {
		return filepath.Join(root, "System32", "drivers", "etc", "hosts")
	}
	if root := os.Getenv("WINDIR"); root != "" {
		return filepath.Join(root, "System32", "drivers", "etc", "hosts")
	}
	return filepath.Join("C:\\Windows", "System32", "drivers", "etc", "hosts")
}
