// nacosconfig 包用于在服务启动时从 Nacos 加载配置。
package nacosconfig

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/nacos-group/nacos-sdk-go/v2/common/constant"
	"github.com/nacos-group/nacos-sdk-go/v2/vo"
)

// Load 从 DEFAULT_GROUP 读取一份 TOML 配置。dst 必须是非空结构体指针，
// 只有解码成功后才会替换其指向的值。默认 Data ID 为 project-APP_ENV，
// 可通过 NACOS_DATA_ID 覆盖。必填环境变量见 README。
// 取消 ctx 可中断重试等待。若 SDK 调用正在执行，Load 会等待该调用返回。
func Load[T any](ctx context.Context, project string, dst *T) error {
	if ctx == nil || dst == nil || reflect.TypeFor[T]().Kind() != reflect.Struct {
		return errors.New("nacosconfig: expected a context and a non-nil pointer to a struct")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	namespace := os.Getenv("NACOS_NAMESPACE")
	dataID, err := resolveDataID(project, namespace)
	if err != nil {
		return err
	}
	server, err := parseServer(os.Getenv("NACOS_ADDR"))
	if err != nil {
		return err
	}
	return loadRemote(ctx, server, namespace, dataID, dst)
}

func parseServer(addr string) (constant.ServerConfig, error) {
	host, portText, err := net.SplitHostPort(addr)
	port, portErr := strconv.ParseUint(portText, 10, 16)
	const maxPort = math.MaxUint16 - constant.RpcPortOffset
	if err != nil || host == "" || strings.ContainsAny(host, "/\\@?#% \t\r\n") || portErr != nil || port == 0 || port > maxPort {
		return constant.ServerConfig{}, fmt.Errorf("nacosconfig: NACOS_ADDR requires a host and port in range 1-%d", maxPort)
	}
	if strings.HasPrefix(addr, "[") {
		if net.ParseIP(host) == nil || !strings.Contains(host, ":") {
			return constant.ServerConfig{}, errors.New("nacosconfig: invalid IPv6 host in NACOS_ADDR")
		}
		// SDK 的鉴权接口直接拼接主机和端口，因此 IPv6 地址需要保留方括号。
		host = "[" + host + "]"
	}
	return constant.ServerConfig{
		IpAddr:      host,
		Port:        port,
		GrpcPort:    port + constant.RpcPortOffset,
		Scheme:      constant.DEFAULT_SERVER_SCHEME,
		ContextPath: constant.DEFAULT_CONTEXT_PATH,
	}, nil
}

func resolveDataID(project, namespace string) (string, error) {
	if strings.TrimSpace(project) == "" {
		return "", errors.New("nacosconfig: project is required")
	}
	if !validID(namespace) {
		return "", errors.New("nacosconfig: missing or invalid NACOS_NAMESPACE")
	}
	for _, name := range []string{"APP_ENV", "NACOS_ADDR", "NACOS_USERNAME", "NACOS_PASSWORD"} {
		if os.Getenv(name) == "" {
			return "", fmt.Errorf("nacosconfig: missing %s", name)
		}
	}
	dataID := os.Getenv("NACOS_DATA_ID")
	if dataID == "" {
		dataID = project + "-" + os.Getenv("APP_ENV")
	}
	if !validID(dataID) {
		return "", errors.New("nacosconfig: invalid data ID")
	}
	return dataID, nil
}

func validID(id string) bool {
	return strings.TrimSpace(id) != "" && id != "." && id != ".." && !strings.ContainsAny(id, "/\\:\x00")
}

func read[T any](ctx context.Context, dataID string, dst *T, get func(vo.ConfigParam) (string, error)) error {
	const attempts = 3
	for attempt := 1; attempt <= attempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		content, err := get(vo.ConfigParam{DataId: dataID, Group: constant.DEFAULT_GROUP})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			if strings.TrimSpace(content) == "" {
				return fmt.Errorf("nacosconfig: data ID %q is missing or empty", dataID)
			}
			var next T
			if _, err := toml.Decode(content, &next); err != nil {
				// 解析错误可能包含配置值，因此这里只返回 Data ID 和目标类型。
				return fmt.Errorf("nacosconfig: could not decode data ID %q as TOML into %T", dataID, next)
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			*dst = next
			return nil
		}
		if attempt < attempts {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return fmt.Errorf("nacosconfig: read of data ID %q failed after %d attempts", dataID, attempts)
}
