package config

import (
	"os"
	"strings"

	"github.com/google/wire"
)

// ProviderSet 提供配置层的依赖
var ProviderSet = wire.NewSet(
	ProvideConfig,
)

// ProvideConfig 提供应用配置
func ProvideConfig() (*Config, error) {
	cfg, err := LoadForBootstrap()
	if err != nil {
		return nil, err
	}
	// Lite channels are routing boundaries, even on a pre-channel installation
	// whose simple-mode configuration still requests a shared scheduler bucket.
	cfg.SimpleMode.GroupIsolation = true
	cfg.SimpleMode.SharedGateway = strings.TrimSpace(os.Getenv("LITE_CONSOLE_HOST")) != "" || strings.TrimSpace(os.Getenv("LITE_NEW_API_URL")) != ""
	return cfg, nil
}
