package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func (a *application) ensureConfigDir() error {
	return os.MkdirAll(a.paths.ConfigDir, 0755)
}

func (a *application) listConfigs() ([]string, error) {
	if err := a.ensureConfigDir(); err != nil {
		return nil, err
	}

	entries, err := os.ReadDir(a.paths.ConfigDir)
	if err != nil {
		return nil, err
	}

	var names []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		names = append(names, strings.TrimSuffix(entry.Name(), ".json"))
	}

	sort.Strings(names)
	return names, nil
}

func (a *application) configPath(name string) string {
	return filepath.Join(a.paths.ConfigDir, name+".json")
}

func (a *application) activeConfigName() string {
	if target, err := os.Readlink(a.paths.ActiveConfig); err == nil {
		return strings.TrimSuffix(filepath.Base(target), ".json")
	}

	if fileInfo, err := os.Stat(a.paths.ActiveConfig); err == nil && fileInfo.Mode().IsRegular() {
		return "default"
	}

	return ""
}

func (a *application) useConfig(name string) error {
	if err := a.ensureConfigDir(); err != nil {
		return err
	}

	source := a.configPath(name)
	if _, err := os.Stat(source); err != nil {
		if os.IsNotExist(err) {
			configs, listErr := a.listConfigsFn()
			if listErr != nil {
				return fmt.Errorf("读取配置列表失败: %w", listErr)
			}
			return fmt.Errorf("配置 %q 不存在 (可用: %s)", name, strings.Join(configs, ", "))
		}
		return fmt.Errorf("读取配置失败: %w", err)
	}

	tempLink := a.paths.ActiveConfig + ".tmp"
	_ = os.Remove(tempLink)

	if err := os.Symlink(source, tempLink); err != nil {
		return err
	}

	if err := os.Rename(tempLink, a.paths.ActiveConfig); err != nil {
		_ = os.Remove(tempLink)
		return err
	}

	return nil
}
