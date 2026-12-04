package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

// Save 将配置对象规范化校验后以 TOML 格式原子写入目标文件。
// 传参：path 为目标配置文件路径，cfg 为待保存的配置对象。
// 返回：保存或校验过程中的错误，成功返回 nil。
func Save(path string, cfg *Config) error {
	// 1. 克隆并校验配置，防止写入非法内容
	snapshot := cfg.Clone()
	if err := NormalizeAndValidate(snapshot); err != nil {
		return err
	}

	// 2. 清理空 map 与空切片，确保生成的 TOML 简洁易读
	for i := range snapshot.ConfigGroups {
		if len(snapshot.ConfigGroups[i].BodyOverrides) == 0 {
			snapshot.ConfigGroups[i].BodyOverrides = nil
		}
		if len(snapshot.ConfigGroups[i].BodyDeleteFields) == 0 {
			snapshot.ConfigGroups[i].BodyDeleteFields = nil
		}
		if len(snapshot.ConfigGroups[i].HeaderOverrides) == 0 {
			snapshot.ConfigGroups[i].HeaderOverrides = nil
		}
	}

	// 3. 序列化为 TOML 字节流
	var buf bytes.Buffer
	encoder := toml.NewEncoder(&buf)
	if err := encoder.Encode(snapshot); err != nil {
		return fmt.Errorf("序列化 TOML 配置失败: %w", err)
	}

	// 4. 确保父目录存在
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("创建配置目录失败: %w", err)
	}

	// 5. 写入同目录临时文件后原子重命名，避免写入中断损坏原配置
	tmpFile, err := os.CreateTemp(dir, ".config-*.toml.tmp")
	if err != nil {
		return fmt.Errorf("创建临时配置文件失败: %w", err)
	}
	tmpPath := tmpFile.Name()

	if err := tmpFile.Chmod(0600); err != nil {
		tmpFile.Close()
		os.Remove(tmpPath)
		return fmt.Errorf("设置临时文件权限失败: %w", err)
	}

	if _, err := tmpFile.Write(buf.Bytes()); err != nil {
		tmpFile.Close()
		os.Remove(tmpPath)
		return fmt.Errorf("写入临时配置文件失败: %w", err)
	}

	if err := tmpFile.Close(); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("关闭临时配置文件失败: %w", err)
	}

	if err := os.Rename(tmpPath, path); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("替换配置文件失败: %w", err)
	}

	return nil
}
