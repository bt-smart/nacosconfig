# nacosconfig

Go 服务启动时调用 `nacosconfig.Load(ctx, project, &cfg)`，从 Nacos 的 `DEFAULT_GROUP` 只读加载一次 TOML 配置。模块路径为 `github.com/bt-smart/nacosconfig`。

| 环境变量 | 含义 |
| --- | --- |
| `APP_ENV` | 必填，部署环境，如 `dev` |
| `NACOS_ADDR` | 必填，单个服务地址，格式为 `host:port`，IPv6 示例为 `[::1]:8848`。主端口范围为 1–64535，gRPC 端口为主端口加 1000 |
| `NACOS_NAMESPACE` | 必填，命名空间 ID |
| `NACOS_USERNAME`、`NACOS_PASSWORD` | 必填，具备读取权限的账号凭据 |
| `NACOS_DATA_ID` | 可选，覆盖默认的 `项目名-APP_ENV` |

最终 Data ID 和命名空间 ID 必须是非空标识，不能为 `.` 或 `..`，也不能包含斜杠、反斜杠、冒号或空字符。

## 服务接入示例

以下示例在服务启动时加载配置，并校验监听端口。

```go
type Config struct {
	Port int `toml:"port"`
}

func LoadConfig(ctx context.Context) (*Config, error) {
	var cfg Config
	if err := nacosconfig.Load(ctx, "example-service", &cfg); err != nil {
		return nil, err
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return nil, errors.New("监听端口必须在 1 到 65535 之间")
	}
	return &cfg, nil
}
```

当 `APP_ENV=dev` 且采用默认命名时，读取的 Data ID 为 `example-service-dev`，对应的 TOML 内容可以是 `port = 8080`。在 `main` 中先加载配置，再初始化日志器并启动服务。加载失败时，启动入口可根据返回的错误决定是否记录日志和退出。

## 加载行为

目标参数须为非空结构体指针。解码从零值开始，成功后整体替换目标值。失败时目标值保持原样。请在业务协程开始读取配置前完成加载。

每次加载创建并关闭 SDK 客户端。远端读取使用 5 秒 SDK 请求超时，发生读取错误时最多尝试 3 次，间隔 1 秒。配置缺失、内容为空或 TOML 解码失败时直接返回错误。配置通过 SDK 的 gRPC 查询直接读入内存，整个加载过程无需本地快照。首次远端加载会将 Nacos SDK 的进程级日志器设为静默，加载失败通过返回值报告。这个设置也作用于同进程的其他 Nacos 客户端，并会替换先前设置的 SDK 日志器。调用方随后可通过 SDK 的 `logger.SetLogger` 重新启用日志。

context 取消可中断重试等待。SDK 的同步初始化和读取调用须等待当前调用返回。业务字段的校验由调用方完成。

## 测试真实 Nacos 连接

在 `NACOS_NAMESPACE` 指定的命名空间、`DEFAULT_GROUP` 分组下创建 Data ID 为 `nacosconfig-test` 的 TOML 配置。

```toml
message = "hello"
count = 3
```

在已设置上述必填环境变量的终端运行以下命令。测试只读取这个专用 Data ID，并打印实际解码出的两个字段。

```sh
go test -tags=integration -run '^TestLoadFromNacos$' -v -count=1
```

测试默认命名时，在同一分组发布相同的 TOML，Data ID 使用 `nacosconfig-${APP_ENV}`（例如 `nacosconfig-dev`）。以下用例会取消设置 `NACOS_DATA_ID`，使用当前 `APP_ENV` 读取并校验配置。

```sh
go test -tags=integration -run '^TestLoadFromNacosDefaultDataID$' -v -count=1
```
