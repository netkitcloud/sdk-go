# sdk-go Nauth App 域签名客户端设计

| 版本 | 说明 | 时间 |
| --- | --- | --- |
| V1.0 | 设计 V1.0：新增 App 域客户端、统一签名传输、并发隔离、错误透传和安全兼容策略 | 2026-12-29 |

## 1. 术语与范围

| 术语 | 定义 |
| --- | --- |
| App 域客户端 | 仅持有 `Host`、`Tenant`、`AppId`、`AppSecret` 的 `NewAppClient`，调用 Nauth `/app/*` 只读接口。 |
| 用户客户端 | 现有 `NewClient`，依赖用户 Token 的用户会话域。 |
| 管理客户端 | 现有 `NewAdmin`，依赖租户管理 Secret 的租户域。 |
| 调用方 | 使用 sdk-go 的业务服务端，不绑定具体业务平台。 |

本设计承接冻结的 Nauth App 域后端契约，契约基线为 Commit `3315d14`。sdk-go 不实现数据库、服务端鉴权或代理验签，不接受 `tenant.Secret` 或用户 Token 作为 App 客户端构造参数。

## 2. 系统拓扑与鉴权时序

```mermaid
flowchart LR
  subgraph Caller["调用方服务端"]
    AppSvc["业务服务<br/>sdk-go NewAppClient"]
  end
  subgraph SDK["sdk-go"]
    Client["AppClient"]
    Transport["统一 HTTP Transport"]
    Signer["HMAC-SHA256 签名器"]
  end
  subgraph Nauth["Nauth"]
    MW["App 域五头/时间窗/防重放"]
    API["GET /app/accesskey/*<br/>GET /app/users/*"]
  end
  AppSvc --> Client --> Transport
  Client --> Signer
  Signer --> MW --> API
```

| 组件 | 职责 | 输入/输出 |
| --- | --- | --- |
| 业务服务 | 提供业务参数并处理 DTO 或错误 | access key、uid / DTO、`HTTPError` |
| `AppClient` | 校验参数、构造 App 路径和请求头 | App 配置、请求级变量 |
| 签名器 | 生成 nonce、规范化路径和 HMAC-SHA256 | path、query、ts、nonce / `x-n-signature` |
| 统一 HTTP Transport | 应用超时、TLS、重定向和连接复用选项 | `*http.Request` / `*http.Response` |
| Nauth App 域 | 校验五请求头、时间窗、防重放并返回业务响应 | HTTP 请求 / 统一响应 |

```mermaid
sequenceDiagram
  autonumber
  participant B as 业务服务
  participant C as sdk-go AppClient
  participant N as Nauth
  B->>C: GetAppAccessKey(accessKey)
  C->>C: url.PathEscape、nonce、Unix ts、签名原文
  C->>N: GET /app/accesskey/{escaped} + 五请求头
  alt 鉴权失败
    N-->>C: 非 2xx 鉴权响应
    C-->>B: HTTPError(status/code/message)
  else 非 2xx
    N-->>C: 网关或服务端错误响应
    C-->>B: HTTPError(status/body/requestID)
  else 2xx 业务码错误
    N-->>C: status=false 或 code!=0
    C-->>B: HTTPError(code/message)
  else 2xx 成功
    N-->>C: status=true、code=0、data
    C-->>B: dto.AccessKey 或 dto.AppDomainUser
  end
```

## 3. 导出 API 与类型

### 3.1 构造选项

```go
type AppClientOptions struct {
    Host              string
    Tenant            string
    AppId             string
    AppSecret         string
    Timeout           time.Duration
    DisableKeepAlives bool
    DisableHTTP2      bool
    HTTPClient        *http.Client
}
func NewAppClient(options AppClientOptions) (*AppClient, error)
```

`Host`、`Tenant`、`AppId`、`AppSecret` 均必填。`Timeout` 为零时使用 5 秒。`HTTPClient` 非空时直接使用调用方注入的客户端及其 Transport、超时和重定向策略，其他选项不改写该客户端。未提供 `HTTPClient` 时由 `buildHTTPClient` 根据上述选项创建统一客户端。类型不包含 `Secret`、`AccessToken`、`UserContext` 或 Token 字段，确保从类型层面不能把租户 Secret 或用户 Token 注入 App 客户端。

### 3.2 方法

```go
func (c *AppClient) GetAppAccessKey(accessKey string) (*dto.AccessKey, error)
func (c *AppClient) GetAppUserById(uid string) (*dto.AppDomainUser, error)
```

- `GetAppAccessKey` 调用 `GET /app/accesskey/{url.PathEscape(accessKey)}`。
- `GetAppUserById` 调用 `GET /app/users/{url.PathEscape(uid)}`。
- 空参数在本地返回参数错误，不发请求。

### 3.3 DTO

`dto.AccessKey` 增加 `AppID string json:"appid,omitempty"`，保留 `UID`、`AccessKey`、`Secret`、`Comment`、`CreatedAt`、`UpdatedAt`。新增文件 `nauth/dto/app_domain_user.go`：

```go
type AppDomainUser struct {
    UID           string `json:"uid"`
    Username      string `json:"username"`
    Nickname      string `json:"nickname"`
    Phone         string `json:"phone,omitempty"`
    IsSuper       bool   `json:"is_super"`
    AccountStatus int    `json:"account_status"`
    AppPermitted  bool   `json:"app_permitted"`
}
```

`account_status` 为 int，Nauth 约定 1 正常、2 封禁，其他值原样保留。`dto.AppDomainUser` 是 App 域只读返回类型，与既有 `nauth/dto/app_user.go` 中供 `ListAppUserDto`/`GetAppUserResponseDto` 使用的管理 DTO `dto.AppUser` 独立，避免类型重名和语义混用。App 客户端不代替业务服务决定 `app_permitted=false` 的放行策略。

## 4. 请求头、签名与防重放

每次 `/app/*` 请求自动生成：

| Header | 值 |
| --- | --- |
| `x-nauth-tenant` | `Tenant` |
| `x-nauth-app` | `AppId` |
| `x-nauth-request-from` | 固定 `sdk-go` |
| `x-nauth-sdk-version` | 模块版本字符串 |
| `x-n-ts` | Unix 秒 |
| `x-n-nonce` | `crypto/rand` 16 字节转 32 位小写 hex |
| `x-n-signature` | AppSecret HMAC-SHA256 小写 hex |

待签串唯一公式与 Nauth `SignatureGinRequest` 对齐。先取请求 URL 的解码后 `Path`，按下述规则得到 `signPath`，再将 query 参数按 key 字典序排序并保留重复 key 的原始值，使用：

```go
strings.Join([]string{
    signPath,
    "x-n-ts="+ts,
    "x-n-nonce="+nonce,
    ...sortedQueryKV,
}, "&")
```

等价的字节级表达式为 `strings.Join([]string{signPath, "x-n-ts="+ts, "x-n-nonce="+nonce, ...sortedQueryKV}, "&")`，不得插入额外分隔符或换行。

`signPath` 不含 `=`。`x-n-ts` 固定在 `x-n-nonce` 之前，两者均在排序 query KV 之前，所有片段均不做 URL 编码。query KV 的格式为 `key=value`，排序只比较 key，值按请求中出现的顺序保留。Body 字段按同一 key 排序后追加到 `sortedQueryKV`，GET App 接口没有 Body。

当 Host 为 `https://nauth.netkit.cloud/api` 这类带 `/api` 前缀时，仅用 `strings.TrimPrefix(req.URL.Path, "/api")` 剥离一个前导 `/api`，Host 不带 `/api` 时保持原路径。禁止使用 `strings.Replace`，避免误删路径中间或参数值里的 `/api`。`signPath` 与服务端 `c.Request.URL.Path` 均按 Go HTTP URL 解码后的路径对齐，路径参数先用 `url.PathEscape` 构造请求，再以服务端收到的解码后 `Path` 参与签名。特殊字符路径参数的黄金向量固定覆盖空格、`+`、`/` 和 Unicode，客户端与 Nauth `SignatureGinRequest` 使用相同解码结果。

调用方不复用 nonce，签名错误由 `HTTPError` 透传。

## 5. 统一传输层

本期统一收口 `buildHTTPClient` 的调用范围。`AppClient`、`AuthenticationClient`（`nauth/client.go`）和 `AuthenticationAdmin`（`nauth/admin.go`）均使用该函数，彻底移除 `InsecureSkipVerify: true` 和无超时客户端。

`buildHTTPClient` 在未注入 `HTTPClient` 时创建 `http.Client`，默认 `Timeout` 为 5 秒，`CheckRedirect` 返回 `http.ErrUseLastResponse`。Transport 恢复标准 TLS 证书校验，不设置 `InsecureSkipVerify`。`DisableKeepAlives` 映射到 `http.Transport.DisableKeepAlives`。`DisableHTTP2` 为 true 时设置 `ForceAttemptHTTP2=false`，并将 `TLSNextProto` 设为 `make(map[string]func(string, *tls.Conn) http.RoundTripper)`，禁止 HTTP/2 协商。`HTTPClient` 非空时直接复用，支持调用方提供自定义 Transport、CA、重定向策略或更长超时。

HTTP 请求体、响应体均关闭。客户端不自动重试非幂等请求。GET 结果未知时由调用方按业务资源再次查询。

## 6. 并发与错误模型

`GetUserByToken` 的完整隔离路径为：在 `client_user.go` 获取 token 后只保存在当前调用的局部变量，调用 `nauth/client.go` 内部请求级发送方法，将 token 作为参数传给 `SendHttpRequestWithToken`，该方法不读取或写入共享 `c.AccessToken`。响应使用不调用 `SetCurrentUser` 或 `SetToken` 的纯解析函数，仅返回当前调用的用户结果。因此 `responseGetUser` 不再写 `c.ClientUser`/`c.AccessToken`，既有 `SendHttpRequest` 对共享 token 的读取路径也不参与该调用。若复用现有请求构造逻辑，必须通过独立临时客户端承载局部 token，且不得写回共享字段。`nauth/client.go` 列入开发计划。

AppClient 为不可变配置，单个实例可并发调用，nonce、请求头和签名均为请求局部变量。

```go
type HTTPError struct {
    StatusCode int
    Code       int
    Message    string
    RequestID  string
    Body       []byte
}
func (e *HTTPError) Error() string
```

HTTPError 解析规则如下：

| 响应 | 判定和字段来源 |
| --- | --- |
| 2xx，`status == true && code == 0` | 成功，解码 `data` 为目标 DTO，不返回 HTTPError。 |
| 2xx，`status == false || code != 0` | 返回 HTTPError，`StatusCode` 为 HTTP 状态，`Code`/`Message` 来自 JSON 业务响应，`RequestID` 取 `x-request-id`，无该头为空。 |
| 非 2xx，JSON | 返回 HTTPError，保留 HTTP 状态及 JSON `code`/`message`，`RequestID` 取 `x-request-id`，`Body` 保留截断后的原始字节。 |
| 非 2xx，非 JSON | 返回 HTTPError，`Code=0`，`Message` 使用 HTTP 状态文本，`RequestID` 取 `x-request-id`，`Body` 保留截断后的原始字节，例如网关 502 HTML。 |

非 2xx 分支在读取并截断响应体后立即关闭 `resp.Body`，测试必须断言该响应体已关闭。网络超时、TLS、JSON 解析和本地参数错误使用包级可判断错误。`20132` 表示 AK 不存在，`10002` 表示用户不存在，调用方可按业务码精细处理。

## 7. 向后兼容与破坏性变更

- `NewClient` 和 `NewAdmin` 的导出方法保持兼容，不把 App 域逻辑混入两者。
- `dto.AccessKey` 增加可选 `appid` 字段，旧 JSON 使用方忽略该字段即可。
- `GetUserByToken` 不再修改共享字段，消除数据竞态，调用方不得依赖该副作用读取 Token 或 ClientUser。
- 默认无超时变为 5 秒超时。需要更长时间的调用方通过 `AppClientOptions.HTTPClient` 注入设置了更大 `Timeout` 的 `*http.Client`。
- 默认客户端禁止重定向。需要自定义重定向行为的调用方通过 `HTTPClient` 注入自己的 `CheckRedirect`。
- 移除 `InsecureSkipVerify: true`，恢复标准 TLS 证书校验。测试环境需通过注入自定义 Transport/CA 迁移，不提供绕过校验的默认开关。
- 非 2xx 错误类型变更为结构化 `HTTPError`，原始业务 `code`/`message` 保留，调用方应从 `errors.As` 读取字段。
- `dto.AppDomainUser` 是新的 App 域返回类型，与既有管理 DTO `dto.AppUser` 不兼容替换，调用方按方法返回类型迁移。

## 8. 数据库变更

**无。** sdk-go 不持有数据库，也不执行迁移。

## 9. TDD 测试计划

测试文件与被测包同目录。先 RED 再 GREEN，再 REFACTOR。覆盖目标不低于 80%。

| 主题 | 关键用例 |
| --- | --- |
| 构造 | 缺 Host/Tenant/AppId/AppSecret，注入 HTTPClient，Timeout/DisableKeepAlives/DisableHTTP2 选项映射 |
| 请求头 | 五请求头存在，nonce 为 32 位小写 hex，时间戳为 Unix 秒 |
| 签名 | 使用固定 key=`secret-key`、ts=`1735689600`、nonce=`00112233445566778899aabbccddeeff` 的黄金向量，与 Nauth `SignatureGinRequest` 比对待签串和 HMAC。分别覆盖 Host 带 `/api`、不带 `/api`，并覆盖 `space value`、`a+b/c`、中文等特殊字符路径参数 |
| API | App AK/User 路径、`dto.AppDomainUser` 字段、20132/10002 业务码透传 |
| 传输 | 5 秒超时、禁止重定向、标准 TLS 校验、DisableKeepAlives、DisableHTTP2、响应体关闭 |
| 并发 | `-race` 下并发 `GetUserByToken` 使用不同 token，断言共享 `c.AccessToken` 与 `c.ClientUser` 均未被改写，AppClient 无 race |
| 错误 | 2xx 成功、2xx 业务码错误、非 2xx JSON、非 2xx HTML 回退 `Code=0`、Body 截断及响应体关闭，`RequestID` 读取 `x-request-id` |
| 兼容 | NewClient/NewAdmin 既有行为、AccessKey 新 appid 字段向后兼容 |

## 10. 开发计划

| 项目内相对路径 | 计划 | 关联契约 |
| --- | --- | --- |
| `nauth/app_client.go` | NewAppClient、请求头、URL 和方法 | App API |
| `nauth/app_transport.go` | buildHTTPClient、TLS/重定向/超时/连接复用/HTTP2 选项 | 传输安全 |
| `nauth/client.go` | 请求级 token 发送、纯响应解析、AuthenticationClient 接入统一传输层 | 并发安全、传输安全 |
| `nauth/admin.go` | AuthenticationAdmin 接入统一传输层和 HTTPError | 传输安全、错误契约 |
| `nauth/dto/accesskey.go`、`nauth/dto/app_domain_user.go` | AppID 与 AppDomainUser DTO | DTO 契约 |
| `nauth/client_user.go` | GetUserByToken 请求级隔离 | 并发安全 |
| `common/signature.go` | 移除 fmt.Println，补齐常量时间辅助方法 | 签名安全 |
| 对应被测包目录 `*_test.go` | TDD、固定签名向量与 race/覆盖率测试 | AC 计划 |

## 11. 项目内文档引用

| 文档 | 用途 |
| --- | --- |
| 本设计冻结契约基线 Commit `3315d14` | `/app/*` 路径、请求头、错误码和 DTO 的已确认基线 |

## 12. 外部文件

| 文件名 | 用途 |
| --- | --- |
| `2026-12-29-Nauth-App域AK鉴权与权限收敛后端设计-V1.0.md` | Nauth App 域路径、签名、请求头、错误码和 DTO 来源 |

## 13. 设计确认记录

| SD 编号 | 关联需求 | 负责人 | 状态 | 提交确认时间 | 确认结论 | 确认版本 | 确认日期 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| SD-SDK-GO-APP-001 | Nauth App 域签名客户端 | 后端开发 | 已确认 | 2026-12-29 | 审核意见闭环后提交复审 | V1.0 | 2026-12-29 |

## 14. 架构影响

| 影响项 | 结论 | 说明 |
| --- | --- | --- |
| 系统架构 | 无架构级变更 | 仅在 sdk-go 内新增 App 域客户端、DTO 和统一传输层配置 |
| 数据库 | 无变更 | sdk-go 不持有数据库 |
| 对外部署 | 无变更 | 纯库扩展，由调用方升级依赖后使用 |
| 架构级文档 | 无需变更 | 不引入新服务、存储或跨组件通信 |
