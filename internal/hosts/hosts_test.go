package hosts

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemoveBackupRemovesBackupFile(t *testing.T) {
	hm := NewHostsManager(t.TempDir())
	if err := os.WriteFile(hm.BackupPath(), []byte("backup"), 0600); err != nil {
		t.Fatalf("write backup: %v", err)
	}

	if err := hm.RemoveBackup(log.New(io.Discard, "", 0).Printf); err != nil {
		t.Fatalf("remove backup: %v", err)
	}

	if _, err := os.Stat(hm.BackupPath()); !os.IsNotExist(err) {
		t.Fatalf("expected backup to be removed, stat err = %v", err)
	}
}

func TestRemoveBackupIgnoresMissingFile(t *testing.T) {
	hm := NewHostsManager(t.TempDir())
	if err := hm.RemoveBackup(log.New(io.Discard, "", 0).Printf); err != nil {
		t.Fatalf("remove backup: %v", err)
	}
}

func TestAddEntryUsesResolvedHostsPath(t *testing.T) {
	tempHosts := filepath.Join(t.TempDir(), "hosts")
	restore := stubHostsFilePath(tempHosts)
	defer restore()

	if err := os.WriteFile(tempHosts, []byte("127.0.0.1 localhost\n"), 0600); err != nil {
		t.Fatalf("write hosts: %v", err)
	}

	hm := NewHostsManager(t.TempDir())
	if err := hm.AddEntry(log.New(io.Discard, "", 0).Printf); err != nil {
		t.Fatalf("add entry: %v", err)
	}

	data, err := os.ReadFile(tempHosts)
	if err != nil {
		t.Fatalf("read hosts: %v", err)
	}
	text := string(data)
	if !strings.Contains(text, hostsMarker) {
		t.Fatalf("expected marker in hosts file: %s", text)
	}
	if !strings.Contains(text, "127.0.0.1 "+hostsDomain) {
		t.Fatalf("expected IPv4 hosts entry: %s", text)
	}
	if !strings.Contains(text, "::1 "+hostsDomain) {
		t.Fatalf("expected IPv6 hosts entry: %s", text)
	}
}

func TestRemoveEntryUsesResolvedHostsPath(t *testing.T) {
	tempHosts := filepath.Join(t.TempDir(), "hosts")
	restore := stubHostsFilePath(tempHosts)
	defer restore()

	content := strings.Join([]string{
		"127.0.0.1 localhost",
		hostsMarker,
		"127.0.0.1 " + hostsDomain,
		"::1 " + hostsDomain,
		"",
	}, "\n")
	if err := os.WriteFile(tempHosts, []byte(content), 0600); err != nil {
		t.Fatalf("write hosts: %v", err)
	}

	hm := NewHostsManager(t.TempDir())
	if err := hm.RemoveEntry(log.New(io.Discard, "", 0).Printf); err != nil {
		t.Fatalf("remove entry: %v", err)
	}

	data, err := os.ReadFile(tempHosts)
	if err != nil {
		t.Fatalf("read hosts: %v", err)
	}
	if got := string(data); got != "127.0.0.1 localhost" {
		t.Fatalf("hosts content = %q, want %q", got, "127.0.0.1 localhost")
	}
}

func TestCustomDomainAddReplaceAndRemove(t *testing.T) {
	tempHosts := filepath.Join(t.TempDir(), "hosts")
	restore := stubHostsFilePath(tempHosts)
	defer restore()

	if err := os.WriteFile(tempHosts, []byte("127.0.0.1 localhost\n"), 0600); err != nil {
		t.Fatalf("write hosts: %v", err)
	}

	dataDir := t.TempDir()
	discard := log.New(io.Discard, "", 0).Printf

	hm1 := NewHostsManagerWithDomain(dataDir, "api.openai.com")
	if err := hm1.AddEntry(discard); err != nil {
		t.Fatalf("add first domain: %v", err)
	}

	hm2 := NewHostsManagerWithDomain(dataDir, "api.custom.local")
	if err := hm2.AddEntry(discard); err != nil {
		t.Fatalf("replace with custom domain: %v", err)
	}

	data, _ := os.ReadFile(tempHosts)
	text := string(data)
	if strings.Contains(text, "api.openai.com") {
		t.Fatalf("old domain should be replaced: %s", text)
	}
	if !strings.Contains(text, "127.0.0.1 api.custom.local") {
		t.Fatalf("expected custom domain entry: %s", text)
	}

	if err := hm2.RemoveEntry(discard); err != nil {
		t.Fatalf("remove custom domain: %v", err)
	}
	cleaned, _ := os.ReadFile(tempHosts)
	if strings.TrimSpace(string(cleaned)) != "127.0.0.1 localhost" {
		t.Fatalf("unexpected remaining hosts: %q", string(cleaned))
	}
}

func stubHostsFilePath(path string) func() {
	original := hostsFilePath
	hostsFilePath = path
	return func() {
		hostsFilePath = original
	}
}
