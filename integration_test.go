//go:build integration

package nacosconfig

import (
	"os"
	"testing"
)

// TestLoadFromNacos 使用本地连接环境变量读取专用测试配置，并打印解码后的字段。
func TestLoadFromNacos(t *testing.T) {
	const dataID = "nacosconfig-test"
	t.Setenv("NACOS_DATA_ID", dataID)
	var cfg testConfig
	if err := Load(t.Context(), "example", &cfg); err != nil {
		t.Fatal(err)
	}
	t.Logf("Data ID=%s，测试配置：message=%q count=%d", dataID, cfg.Message, cfg.Count)
	if cfg != (testConfig{Message: "hello", Count: 3}) {
		t.Fatal("读取的配置与测试样例不一致")
	}
}

// TestLoadFromNacosDefaultDataID 验证未设置 NACOS_DATA_ID 时按服务名和当前 APP_ENV 读取配置。
func TestLoadFromNacosDefaultDataID(t *testing.T) {
	const service = "nacosconfig"
	// 先让测试框架保存原值，以便测试结束后恢复环境。
	t.Setenv("NACOS_DATA_ID", "")
	if err := os.Unsetenv("NACOS_DATA_ID"); err != nil {
		t.Fatal(err)
	}
	var cfg testConfig
	if err := Load(t.Context(), service, &cfg); err != nil {
		t.Fatal(err)
	}
	t.Logf("默认 Data ID=%s-%s，测试配置：message=%q count=%d", service, os.Getenv("APP_ENV"), cfg.Message, cfg.Count)
	if cfg != (testConfig{Message: "hello", Count: 3}) {
		t.Fatal("默认 Data ID 对应的配置与测试样例不一致")
	}
}
