package nacosconfig

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"testing"

	wire "github.com/nacos-group/nacos-sdk-go/v2/api/grpc"
	"github.com/nacos-group/nacos-sdk-go/v2/common/constant"
	"github.com/nacos-group/nacos-sdk-go/v2/common/logger"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/anypb"
)

type configServer struct {
	wire.UnimplementedRequestServer
	wire.UnimplementedBiRequestStreamServer
}

func (configServer) Request(ctx context.Context, p *wire.Payload) (*wire.Payload, error) {
	var kind, body string
	switch p.GetMetadata().GetType() {
	case "ServerCheckRequest":
		kind, body = "ServerCheckResponse", `{"success":true,"connectionId":"local"}`
	case "ConfigQueryRequest":
		var q struct{ Group, DataId, Tenant string }
		if err := json.Unmarshal(p.GetBody().GetValue(), &q); err != nil {
			return nil, err
		}
		if q.Group != "DEFAULT_GROUP" || q.DataId != "example-dev" || q.Tenant != "local" || p.Metadata.Headers["accessToken"] != "test-token" {
			return nil, fmt.Errorf("unexpected config query")
		}
		kind, body = "ConfigQueryResponse", `{"success":true,"content":"Port=8080"}`
	default:
		return nil, fmt.Errorf("unexpected RPC %q", p.Metadata.Type)
	}
	return &wire.Payload{Metadata: &wire.Metadata{Type: kind}, Body: &anypb.Any{Value: []byte(body)}}, nil
}

func (configServer) RequestBiStream(stream wire.BiRequestStream_RequestBiStreamServer) error {
	<-stream.Context().Done()
	return nil
}

func TestConcurrentLoad(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "::1"} {
		t.Run(host, func(t *testing.T) {
			auth, rpc := listenPair(t, host)
			httpServer := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/nacos/v1/auth/users/login" || r.PostFormValue("username") != "user" || r.PostFormValue("password") != "test" {
					http.Error(w, "invalid login", http.StatusUnauthorized)
					return
				}
				io.WriteString(w, `{"accessToken":"test-token","tokenTtl":3600}`)
			})}
			go httpServer.Serve(auth)
			defer httpServer.Close()

			srv := grpc.NewServer()
			wire.RegisterRequestServer(srv, configServer{})
			wire.RegisterBiRequestStreamServer(srv, configServer{})
			go srv.Serve(rpc)
			defer srv.Stop()

			t.Setenv("NACOS_ADDR", auth.Addr().String())
			t.Setenv("APP_ENV", "dev")
			t.Setenv("NACOS_NAMESPACE", "local")
			t.Setenv("NACOS_DATA_ID", "")
			t.Setenv("NACOS_USERNAME", "user")
			t.Setenv("NACOS_PASSWORD", "test")
			// 临时路径无法容纳文件时，远端读取也应成功。
			blocked := filepath.Join(t.TempDir(), "file")
			if err := os.WriteFile(blocked, nil, 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("TMPDIR", blocked)
			var group sync.WaitGroup
			for range 8 {
				group.Go(func() {
					var cfg serviceConfig
					if err := Load(t.Context(), "example", &cfg); err != nil || cfg.Port != 8080 {
						t.Errorf("Load returned %+v, %v", cfg, err)
					}
				})
			}
			group.Wait()
		})
	}
}

func listenPair(t *testing.T, host string) (net.Listener, net.Listener) {
	t.Helper()
	for range 32 {
		auth, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
		if err != nil {
			if host == "::1" && (errors.Is(err, syscall.EAFNOSUPPORT) || errors.Is(err, syscall.EADDRNOTAVAIL)) {
				t.Skipf("IPv6 unavailable: %v", err)
			}
			t.Fatal(err)
		}
		port := auth.Addr().(*net.TCPAddr).Port + constant.RpcPortOffset
		if port <= 65535 {
			rpc, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
			if err == nil {
				return auth, rpc
			}
		}
		auth.Close()
	}
	t.Fatal("could not allocate the Nacos port pair")
	return nil, nil
}

func TestSDKLogsAreSilent(t *testing.T) {
	// 使用独立进程检查首次初始化，避免其他测试设置的进程级日志器影响结果。
	if os.Getenv("NACOSCONFIG_TEST_LOG_CHILD") == "1" {
		silenceSDKLogs()
		logger.Errorf("测试 SDK 错误输出")
		os.Exit(0)
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestSDKLogsAreSilent$")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "NACOSCONFIG_TEST_LOG_CHILD=1", "TMPDIR="+dir, "TMP="+dir, "TEMP="+dir)
	if output, err := cmd.CombinedOutput(); err != nil || len(output) != 0 {
		t.Fatalf("unexpected SDK output %q, error %v", output, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("unexpected SDK files %v, error %v", entries, err)
	}
}
