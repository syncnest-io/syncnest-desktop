package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/samber/do/v2"
)

const dataDirectoryEnv = "SYNCNEST_DATA_DIR"

type StoreConfig struct {
	DatabasePath     string
	LegacyConfigPath string
}

func Init(i do.Injector) error {
	dataDir, err := appDataDirectory()
	if err != nil {
		return err
	}
	do.ProvideValue(i, StoreConfig{
		DatabasePath:     filepath.Join(dataDir, "syncnest.db"),
		LegacyConfigPath: filepath.Join(dataDir, "folders.json"),
	})
	do.ProvideValue(i, defaultAppConfig())
	do.ProvideValue(i, serverConfigFromEnvironment())
	do.ProvideValue(i, updateConfigFromEnvironment())
	registerSQLite(i)
	return nil
}

func appDataDirectory() (string, error) {
	if override := strings.TrimSpace(os.Getenv(dataDirectoryEnv)); override != "" {
		absolutePath, err := filepath.Abs(override)
		if err != nil {
			return "", fmt.Errorf("解析数据目录: %w", err)
		}
		return filepath.Clean(absolutePath), nil
	}

	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("读取用户配置目录: %w", err)
	}
	return filepath.Join(configDir, "SyncNest"), nil
}
