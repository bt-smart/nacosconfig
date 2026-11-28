package nacosconfig

import (
	"os"
	"os/exec"
	"testing"

	"github.com/nacos-group/nacos-sdk-go/v2/common/logger"
)

// TestSDKLogsAreSilent 验证 SDK 记录错误时不会输出日志或创建文件。
func TestSDKLogsAreSilent(t *testing.T) {
	const (
		testLogChild = "NACOSCONFIG_TEST_LOG_CHILD"
		tmpDir       = "TMPDIR"
		tmp          = "TMP"
		temp         = "TEMP"
	)

	// 使用独立进程检查首次初始化，避免其他测试设置的进程级日志器影响结果。
	if os.Getenv(testLogChild) == "1" {
		silenceSDKLogs()
		logger.Errorf("测试 SDK 错误输出")
		os.Exit(0)
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestSDKLogsAreSilent$")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), testLogChild+"=1", tmpDir+"="+dir, tmp+"="+dir, temp+"="+dir)
	if output, err := cmd.CombinedOutput(); err != nil || len(output) != 0 {
		t.Fatalf("unexpected SDK output %q, error %v", output, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("unexpected SDK files %v, error %v", entries, err)
	}
}
