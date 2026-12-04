package hosts

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	hostsMarker     = "# Added by OpenHijack"
	hostsDomain     = "api.openai.com"
	hostsBackupName = "hosts.backup"
)

var hostsIPs = []string{"127.0.0.1", "::1"}
var hostsFilePath = defaultHostsFilePath()

// HostsManager 负责管理系统 hosts 文件中的 OpenHijack 本地劫持条目与备份。
type HostsManager struct {
	dataDir string
	domain  string
}

// NewHostsManager 创建使用默认劫持域名 (api.openai.com) 的 hosts 管理器。
// 传参：dataDir 为备份数据存放目录。
// 返回：HostsManager 指针。
func NewHostsManager(dataDir string) *HostsManager {
	return NewHostsManagerWithDomain(dataDir, hostsDomain)
}

// NewHostsManagerWithDomain 创建指定本地劫持域名的 hosts 管理器。
// 传参：dataDir 为备份数据目录，domain 为待指向 127.0.0.1 的目标域名。
// 返回：HostsManager 指针。
func NewHostsManagerWithDomain(dataDir string, domain string) *HostsManager {
	d := strings.TrimSpace(domain)
	if d == "" {
		d = hostsDomain
	}
	return &HostsManager{
		dataDir: dataDir,
		domain:  d,
	}
}

// Domain 返回当前管理器使用的本地劫持域名。
// 返回：域名字符串。
func (hm *HostsManager) Domain() string {
	if strings.TrimSpace(hm.domain) == "" {
		return hostsDomain
	}
	return hm.domain
}

func (hm *HostsManager) BackupPath() string {
	return filepath.Join(hm.dataDir, hostsBackupName)
}

func (hm *HostsManager) RemoveBackup(logf func(string, ...interface{})) error {
	path := hm.BackupPath()
	if err := os.Remove(path); err != nil {
		if os.IsNotExist(err) {
			logf("hosts 备份文件不存在，跳过移除: %s", path)
			return nil
		}
		return fmt.Errorf("移除 hosts 备份失败: %w", err)
	}
	logf("已移除 hosts 备份: %s", path)
	return nil
}

func (hm *HostsManager) BackupHosts(logf func(string, ...interface{})) error {
	src, err := os.ReadFile(hostsFilePath)
	if err != nil {
		return fmt.Errorf("读取 hosts 文件失败: %w", err)
	}
	if err := os.MkdirAll(hm.dataDir, 0755); err != nil {
		return fmt.Errorf("创建数据目录失败: %w", err)
	}
	if err := os.WriteFile(hm.BackupPath(), src, 0644); err != nil {
		return fmt.Errorf("备份 hosts 文件失败: %w", err)
	}
	logf("hosts 文件已备份到 %s", hm.BackupPath())
	return nil
}

// AddEntry 向系统 hosts 文件写入或更新当前劫持域名的回环映射条目。
// 传参：logf 为日志打印回调。
// 返回：读写错误，成功返回 nil。
func (hm *HostsManager) AddEntry(logf func(string, ...interface{})) error {
	// 1. 写入前先备份当前 hosts 文件
	if err := hm.BackupHosts(logf); err != nil {
		return err
	}

	content, err := os.ReadFile(hostsFilePath)
	if err != nil {
		return fmt.Errorf("读取 hosts 文件失败: %w", err)
	}

	domain := hm.Domain()
	baseText := string(content)

	// 2. 若已存在旧 OpenHijack 块，先移除以便按最新域名刷新条目
	if bytes.Contains(content, []byte(hostsMarker)) {
		if strings.Contains(baseText, "127.0.0.1 "+domain) && strings.Contains(baseText, "::1 "+domain) {
			logf("【系统环境】【Hosts管理】hosts 文件中已存在目标域名条目 (%s)，跳过添加", domain)
			return nil
		}
		baseText = removeHostsBlock(baseText)
	}

	// 3. 拼接新劫持域名映射块并写回 hosts
	var buf strings.Builder
	buf.WriteString(baseText)
	if len(baseText) > 0 && baseText[len(baseText)-1] != '\n' {
		buf.WriteByte('\n')
	}
	buf.WriteString(hostsMarker)
	buf.WriteByte('\n')
	for _, ip := range hostsIPs {
		buf.WriteString(ip)
		buf.WriteByte(' ')
		buf.WriteString(domain)
		buf.WriteByte('\n')
	}

	if err := os.WriteFile(hostsFilePath, []byte(buf.String()), 0644); err != nil {
		return fmt.Errorf("写入 hosts 文件失败: %w", err)
	}

	logf("【系统环境】【Hosts管理】已添加 hosts 条目: %s -> %s", strings.Join(hostsIPs, ", "), domain)
	return nil
}

// RemoveEntry 从系统 hosts 文件中清除由 OpenHijack 写入的条目块。
// 传参：logf 为日志打印回调。
// 返回：读写错误，成功返回 nil。
func (hm *HostsManager) RemoveEntry(logf func(string, ...interface{})) error {
	content, err := os.ReadFile(hostsFilePath)
	if err != nil {
		return fmt.Errorf("读取 hosts 文件失败: %w", err)
	}

	if !bytes.Contains(content, []byte(hostsMarker)) {
		logf("hosts 文件中不存在 OpenHijack 条目，跳过移除")
		return nil
	}

	cleaned := removeHostsBlock(string(content))
	if err := os.WriteFile(hostsFilePath, []byte(cleaned), 0644); err != nil {
		return fmt.Errorf("写入 hosts 文件失败: %w", err)
	}

	logf("已移除 hosts 中的 OpenHijack 条目")
	return nil
}

func (hm *HostsManager) RestoreHosts(logf func(string, ...interface{})) error {
	bp := hm.BackupPath()
	if _, err := os.Stat(bp); os.IsNotExist(err) {
		logf("hosts 备份文件不存在，跳过恢复")
		return nil
	}
	data, err := os.ReadFile(bp)
	if err != nil {
		return fmt.Errorf("读取 hosts 备份失败: %w", err)
	}
	if err := os.WriteFile(hostsFilePath, data, 0644); err != nil {
		return fmt.Errorf("恢复 hosts 文件失败: %w", err)
	}
	logf("hosts 文件已从备份恢复")
	return nil
}

// removeHostsBlock 删除 hosts 文件中由 hostsMarker 引导的回环映射块（兼容任意自定义劫持域名）。
// 传参：content 为原始 hosts 文本内容。
// 返回：清理后的 hosts 文本内容。
func removeHostsBlock(content string) string {
	scanner := bufio.NewScanner(strings.NewReader(content))
	var result []string
	skip := false
	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == hostsMarker {
			skip = true
			continue
		}
		if skip {
			fields := strings.Fields(strings.TrimSpace(line))
			isEntry := false
			if len(fields) == 2 {
				for _, ip := range hostsIPs {
					if fields[0] == ip {
						isEntry = true
						break
					}
				}
			}
			if isEntry {
				continue
			}
			skip = false
		}
		result = append(result, line)
	}

	var buf bytes.Buffer
	for i, line := range result {
		if i > 0 {
			buf.WriteByte('\n')
		}
		buf.WriteString(line)
	}
	return buf.String()
}
