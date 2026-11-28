package nacosconfig

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"testing/synctest"
)

type testConfig struct {
	Message string `toml:"message"`
	Count   int    `toml:"count"`
}

// TestResolveDataID 验证默认和自定义 Data ID，以及缺少必填环境变量时的错误。
func TestResolveDataID(t *testing.T) {
	t.Setenv("NACOS_ADDR", "localhost:8848")
	t.Setenv("NACOS_USERNAME", "user")
	t.Setenv("NACOS_PASSWORD", "test")
	t.Setenv("NACOS_NAMESPACE", "local")
	t.Setenv("APP_ENV", "dev")
	t.Setenv("NACOS_DATA_ID", "")
	for override, want := range map[string]string{"": "example-dev", "api": "api"} {
		t.Setenv("NACOS_DATA_ID", override)
		id, err := resolveDataID("example", os.Getenv("NACOS_NAMESPACE"))
		if id != want || err != nil {
			t.Fatalf("got %q, %v; want %q", id, err, want)
		}
	}
	t.Setenv("NACOS_DATA_ID", "override")
	for _, key := range []string{"APP_ENV", "NACOS_ADDR", "NACOS_USERNAME", "NACOS_PASSWORD", "NACOS_NAMESPACE"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, "")
			if _, err := resolveDataID("example", os.Getenv("NACOS_NAMESPACE")); err == nil || !strings.Contains(err.Error(), key) {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
	t.Setenv("NACOS_ADDR", "localhost:invalid")
	if err := Load(t.Context(), "example", &testConfig{}); err == nil || !strings.Contains(err.Error(), "NACOS_ADDR") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// TestRead 验证重试、TOML 解码和失败时保留原配置。
func TestRead(t *testing.T) {
	for _, tc := range []struct {
		name      string
		content   string
		failures  int
		wantCalls int
		wantErr   bool
	}{
		{"success on retry", "message='hello'", 1, 2, false},
		{"retry exhausted", "", 3, 3, true},
		{"empty", " \n", 0, 1, true},
		{"partial decode", "message='test'\ncount='sensitive-value'", 0, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dst := testConfig{"old", 1234}
				calls := 0
				err := read(t.Context(), "example-dev", &dst, func() (string, error) {
					calls++
					if calls <= tc.failures {
						return "", errors.New("sensitive-value")
					}
					return tc.content, nil
				})
				if calls != tc.wantCalls || (err != nil) != tc.wantErr {
					t.Fatalf("calls=%d err=%v", calls, err)
				}
				want := testConfig{Message: "hello"}
				if tc.wantErr {
					want = testConfig{"old", 1234}
					if strings.Contains(err.Error(), "sensitive-value") {
						t.Fatal("error contains config value")
					}
				}
				if err == nil {
					t.Logf("读取到的测试配置：message=%q count=%d", dst.Message, dst.Count)
				}
				if dst != want {
					t.Errorf("got %+v, want %+v", dst, want)
				}
			})
		})
	}
}

// TestCancellation 验证取消读取后返回上下文错误并保留原配置。
func TestCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	dst := testConfig{Message: "old"}
	err := read(ctx, "id", &dst, func() (string, error) {
		cancel()
		return "message='new'", nil
	})
	if !errors.Is(err, context.Canceled) || dst.Message != "old" {
		t.Fatalf("dst=%v err=%v", dst, err)
	}
}

// TestServerAddress 验证主机地址格式及 gRPC 端口的边界。
func TestServerAddress(t *testing.T) {
	for _, tc := range []struct {
		addr, host string
		port       uint64
	}{
		{"localhost:1", "localhost", 1001},
		{"[::1]:8848", "[::1]", 9848},
		{"127.0.0.1:64535", "127.0.0.1", 65535},
	} {
		s, err := parseServer(tc.addr)
		if err != nil || s.IpAddr != tc.host || s.GrpcPort != tc.port {
			t.Errorf("parseServer(%q) = %+v, %v", tc.addr, s, err)
		}
	}
	for _, addr := range []string{"host:0", "host:64536", "host:65535", "::1:8848", "[invalid]:8848", ":8848", "host/path:8848"} {
		if _, err := parseServer(addr); err == nil {
			t.Errorf("accepted invalid address %q", addr)
		}
	}
}

// TestLoadRejectsInvalidIDs 验证加载前会拒绝非法的 Data ID 和命名空间。
func TestLoadRejectsInvalidIDs(t *testing.T) {
	t.Setenv("NACOS_ADDR", "localhost:8848")
	t.Setenv("APP_ENV", "dev")
	t.Setenv("NACOS_NAMESPACE", "local")
	t.Setenv("NACOS_DATA_ID", "")
	t.Setenv("NACOS_USERNAME", "user")
	t.Setenv("NACOS_PASSWORD", "test")
	for _, tc := range []struct{ key, value, project, want string }{
		{"NACOS_DATA_ID", "../config", "example", "data ID"},
		{"APP_ENV", "env/dev", "example", "data ID"},
		{"APP_ENV", "dev", "foo/bar", "data ID"},
		{"NACOS_NAMESPACE", `a\b`, "example", "NACOS_NAMESPACE"},
		{"NACOS_NAMESPACE", "..", "example", "NACOS_NAMESPACE"},
	} {
		t.Run(tc.key+tc.value, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			cfg := testConfig{Count: 1234}
			if err := Load(t.Context(), tc.project, &cfg); err == nil || !strings.Contains(err.Error(), tc.want) || cfg.Count != 1234 {
				t.Errorf("Load returned %+v, %v", cfg, err)
			}
		})
	}
}
