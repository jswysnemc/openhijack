//go:build !windows

package main

import (
	"os"
	"os/exec"
	"syscall"
)

func isElevated() bool {
	return os.Geteuid() == 0
}

func relaunchElevatedServe(configPath string, forwardedArgs []string) error {
	selfPath, err := os.Executable()
	if err != nil {
		return err
	}

	args := []string{selfPath, "elevate", "--config", configPath}
	args = append(args, forwardedArgs...)

	cmd := exec.Command("sudo", args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = os.Environ()
	return cmd.Run()
}

func relaunchElevatedCleanup(forwardedArgs []string) error {
	selfPath, err := os.Executable()
	if err != nil {
		return err
	}

	args := []string{selfPath, "cleanup"}
	args = append(args, forwardedArgs...)

	cmd := exec.Command("sudo", args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = os.Environ()
	return cmd.Run()
}

func runServeWithCurrentPrivileges(configPath string, forwardedArgs []string) error {
	args := []string{"serve", "--config", configPath}
	args = append(args, forwardedArgs...)

	bin, err := exec.LookPath("openhijack")
	if err != nil {
		bin, err = os.Executable()
		if err != nil {
			return err
		}
	}

	return syscall.Exec(bin, append([]string{"openhijack"}, args...), os.Environ())
}
