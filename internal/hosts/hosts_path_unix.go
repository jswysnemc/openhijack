//go:build !windows

package hosts

func defaultHostsFilePath() string {
	return "/etc/hosts"
}
