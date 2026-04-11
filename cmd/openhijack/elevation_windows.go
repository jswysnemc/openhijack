//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

const windowsAdminCheckScript = "[bool](([Security.Principal.WindowsPrincipal] [Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator))"

func isElevated() bool {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", windowsAdminCheckScript)
	out, err := cmd.Output()
	return err == nil && strings.EqualFold(strings.TrimSpace(string(out)), "True")
}

func relaunchElevatedServe(configPath string, forwardedArgs []string) error {
	args := []string{"elevate", "--config", configPath}
	args = append(args, forwardedArgs...)
	return startElevatedProcess(args)
}

func relaunchElevatedCleanup(forwardedArgs []string) error {
	args := []string{"cleanup"}
	args = append(args, forwardedArgs...)
	return startElevatedProcess(args)
}

func runServeWithCurrentPrivileges(configPath string, forwardedArgs []string) error {
	selfPath, err := os.Executable()
	if err != nil {
		return err
	}

	args := []string{"serve", "--config", configPath}
	args = append(args, forwardedArgs...)

	cmd := exec.Command(selfPath, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = os.Environ()
	return cmd.Run()
}

func startElevatedProcess(args []string) error {
	selfPath, err := os.Executable()
	if err != nil {
		return err
	}

	cwd, err := os.Getwd()
	if err != nil {
		return err
	}

	if sudoPath, err := exec.LookPath("sudo.exe"); err == nil && windowsSudoSupportsInline(sudoPath) {
		return startElevatedProcessWithWindowsSudo(sudoPath, selfPath, cwd, args)
	}

	fmt.Fprintln(os.Stderr, "[openhijack] Windows sudo inline 不可用，回退为新窗口提权")
	return startElevatedProcessWithPowerShell(selfPath, cwd, args)
}

func startElevatedProcessWithWindowsSudo(sudoPath string, selfPath string, cwd string, args []string) error {
	cmd := exec.Command(sudoPath, buildWindowsSudoArgs(cwd, selfPath, args)...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = os.Environ()
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("sudo inline 提权失败: %w", err)
	}
	return nil
}

func startElevatedProcessWithPowerShell(selfPath string, cwd string, args []string) error {
	elevatedShell := preferredPowerShell()
	elevatedArgs := []string{
		"-NoLogo",
		"-NoProfile",
		"-Command",
		buildElevatedPowerShellCommand(selfPath, args),
	}

	script := fmt.Sprintf(
		"$proc = Start-Process -FilePath %s -ArgumentList %s -WorkingDirectory %s -Verb RunAs -Wait -PassThru; exit $proc.ExitCode",
		powerShellQuoted(elevatedShell),
		powerShellArray(elevatedArgs),
		powerShellQuoted(cwd),
	)

	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func buildWindowsSudoArgs(cwd string, executable string, args []string) []string {
	result := []string{"--inline", "-D", cwd, executable}
	return append(result, args...)
}

func windowsSudoSupportsInline(sudoPath string) bool {
	cmd := exec.Command(sudoPath, "config")
	out, err := cmd.Output()
	if err != nil {
		return true
	}

	return windowsSudoOutputSupportsInline(string(out))
}

func windowsSudoOutputSupportsInline(output string) bool {
	text := strings.ToLower(output)
	if strings.Contains(text, "force new window") || strings.Contains(text, "new window") {
		return false
	}
	if strings.Contains(output, "强制新建窗口") || strings.Contains(output, "新建窗口") {
		return false
	}
	return true
}

func preferredPowerShell() string {
	if _, err := exec.LookPath("pwsh.exe"); err == nil {
		return "pwsh.exe"
	}
	return "powershell.exe"
}

func buildElevatedPowerShellCommand(executable string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, powerShellQuoted(executable))
	for _, arg := range args {
		parts = append(parts, powerShellQuoted(arg))
	}
	return "& " + strings.Join(parts, " ") + "; exit $LASTEXITCODE"
}

func powerShellArray(args []string) string {
	if len(args) == 0 {
		return "@()"
	}

	quoted := make([]string, 0, len(args))
	for _, arg := range args {
		quoted = append(quoted, powerShellQuoted(arg))
	}
	return "@(" + strings.Join(quoted, ", ") + ")"
}

func powerShellQuoted(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}
