package nacosconfig

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync"

	"github.com/nacos-group/nacos-sdk-go/v2/common/constant"
	"github.com/nacos-group/nacos-sdk-go/v2/common/http_agent"
	"github.com/nacos-group/nacos-sdk-go/v2/common/logger"
	"github.com/nacos-group/nacos-sdk-go/v2/common/nacos_server"
	"github.com/nacos-group/nacos-sdk-go/v2/common/remote/rpc"
	"github.com/nacos-group/nacos-sdk-go/v2/common/remote/rpc/rpc_request"
	"github.com/nacos-group/nacos-sdk-go/v2/common/remote/rpc/rpc_response"
	"github.com/nacos-group/nacos-sdk-go/v2/common/security"
	"github.com/nacos-group/nacos-sdk-go/v2/util"
	"github.com/nacos-group/nacos-sdk-go/v2/vo"
	"go.uber.org/zap"
)

// SDK 共用进程级日志器。首次远端加载时设为静默，后续加载尊重调用方重新设置的日志器。
var silenceSDKLogs = sync.OnceFunc(func() {
	logger.SetLogger(&logger.NacosLogger{SugaredLogger: zap.NewNop().Sugar()})
})

// 直接使用 SDK 的配置查询 RPC，避免高层 GetConfig 写入配置快照。
func loadRemote[T any](ctx context.Context, endpoint constant.ServerConfig, namespace, dataID string, dst *T) error {
	const timeoutMs = 5000
	cfg := constant.ClientConfig{
		NamespaceId: namespace,
		Username:    os.Getenv("NACOS_USERNAME"),
		Password:    os.Getenv("NACOS_PASSWORD"),
		TimeoutMs:   timeoutMs,
	}
	silenceSDKLogs()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	server, err := nacos_server.NewNacosServer(ctx, []constant.ServerConfig{endpoint}, cfg, &http_agent.HttpAgent{}, timeoutMs, "", nil)
	if err != nil {
		return fmt.Errorf("nacosconfig: could not initialize SDK for data ID %q", dataID)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	labels := map[string]string{
		constant.LABEL_SOURCE:   constant.LABEL_SOURCE_SDK,
		constant.LABEL_MODULE:   constant.LABEL_MODULE_CONFIG,
		constant.APPNAME_HEADER: cfg.AppName,
		"taskId":                "0",
	}
	transport, err := rpc.CreateClient(ctx, "nacosconfig-"+rand.Text(), rpc.GRPC, labels, server, &cfg.TLSCfg, nil)
	if err != nil {
		return errors.New("nacosconfig: could not initialize RPC client")
	}
	client := transport.GetRpcClient()
	client.Tenant = namespace
	client.Start()
	defer client.Shutdown()

	return read(ctx, dataID, dst, func(param vo.ConfigParam) (string, error) {
		query := rpc_request.NewConfigQueryRequest(param.Group, param.DataId, namespace)
		headers := query.GetHeaders()
		server.InjectSecurityInfo(headers, security.BuildConfigResourceByRequest(query))
		now := strconv.FormatInt(util.CurrentMillis(), 10)
		headers[constant.CLIENT_REQUEST_TS_HEADER] = now
		headers[constant.CLIENT_REQUEST_TOKEN_HEADER] = util.Md5(now + cfg.AppKey)
		headers[constant.CLIENT_APPNAME_HEADER] = cfg.AppName
		headers[constant.EX_CONFIG_INFO] = "true"
		headers[constant.CHARSET_KEY] = "utf-8"
		headers["notify"] = "false"
		resp, err := client.Request(query, timeoutMs)
		if err != nil {
			return "", err
		}
		config, ok := resp.(*rpc_response.ConfigQueryResponse)
		if !ok || config.Response == nil {
			return "", errors.New("nacosconfig: unexpected config response")
		}
		if !config.IsSuccess() {
			// Nacos 使用错误码 300 表示配置不存在。
			if config.GetErrorCode() == 300 {
				return "", nil
			}
			return "", fmt.Errorf("nacosconfig: config query failed with code %d", config.GetErrorCode())
		}
		return config.Content, nil
	})
}
