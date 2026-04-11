//go:build windows

package main

import "testing"

func TestBuildWindowsSudoArgs(t *testing.T) {
	args := buildWindowsSudoArgs(`D:\Users\snemc\Desktop\workcpace\openhijack`, `D:\Users\snemc\Desktop\workcpace\openhijack\openhijack.exe`, []string{
		"elevate",
		"--config",
		`C:\Users\snemc\.config\openhijack\config.toml`,
	})

	want := []string{
		"--inline",
		"-D",
		`D:\Users\snemc\Desktop\workcpace\openhijack`,
		`D:\Users\snemc\Desktop\workcpace\openhijack\openhijack.exe`,
		"elevate",
		"--config",
		`C:\Users\snemc\.config\openhijack\config.toml`,
	}

	if len(args) != len(want) {
		t.Fatalf("len(args) = %d, want %d", len(args), len(want))
	}
	for i := range want {
		if args[i] != want[i] {
			t.Fatalf("args[%d] = %q, want %q", i, args[i], want[i])
		}
	}
}

func TestWindowsSudoConfigParser(t *testing.T) {
	cases := []struct {
		name   string
		output string
		want   bool
	}{
		{
			name:   "force new window english",
			output: "Sudo is currently configured to require a new window on this machine",
			want:   false,
		},
		{
			name:   "force new window chinese",
			output: "Sudo 当前在此计算机上处于强制新建窗口模式",
			want:   false,
		},
		{
			name:   "inline-capable config",
			output: "Sudo is currently configured in normal mode on this machine",
			want:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := windowsSudoOutputSupportsInline(tc.output)
			if got != tc.want {
				t.Fatalf("supportsInline = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestBuildElevatedPowerShellCommand(t *testing.T) {
	command := buildElevatedPowerShellCommand(`C:\Program Files\OpenHijack\openhijack.exe`, []string{
		"elevate",
		"--config",
		`C:\Users\snemc\.config\openhijack\config.toml`,
		"--debug",
	})

	want := `& 'C:\Program Files\OpenHijack\openhijack.exe' 'elevate' '--config' 'C:\Users\snemc\.config\openhijack\config.toml' '--debug'; exit $LASTEXITCODE`
	if command != want {
		t.Fatalf("command = %q, want %q", command, want)
	}
}

func TestPowerShellQuotedEscapesSingleQuotes(t *testing.T) {
	got := powerShellQuoted(`C:\Users\o'hara\openhijack.exe`)
	want := `'C:\Users\o''hara\openhijack.exe'`
	if got != want {
		t.Fatalf("quoted = %q, want %q", got, want)
	}
}
