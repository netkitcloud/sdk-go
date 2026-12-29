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

本设计承接冻结的 Nauth App 域后端契约。sdk-go 不实现数据库、服务端鉴权或代理验签，不接受 `tenant.Secret` 或用户 Token 作为 App 客户端构造参数。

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

```mermaid
sequenceDiagram
  autonumber
  participant B as 业务服务
  participant C as sdk-go AppClient
  participant N as Nauth
  B->>C: GetAppAccessKey(accessKey)
  C->>C: url.PathEscape、nonce、Unix ts、签名原文
  C->>N: GET /app/accesskey/{escaped} + 五请求头
  N-->>C: 统一响应或业务错误
  C-->>B: dto.AccessKey 或 HTTPError
```

## 3. 导出 API 与类型

### 3.1 构造选项

```go
type AppClientOptions struct {
    Host       string
    Tenant     string
    AppId      string
    AppSecret  string
    HTTPClient *http.Client
}
func NewAppClient(options AppClientOptions) (*AppClient, error)
```

`Host`、`Tenant`、`AppId`、`AppSecret` 均必填。`HTTPClient` 可选，未提供时使用统一默认客户端。类型不包含 `Secret`、`AccessToken`、`UserContext` 或 Token 字段，确保从类型层面不能把租户 Secret 或用户 Token 注入 App 客户端。

### 3.2 方法

```go
func (c *AppClient) GetAppAccessKey(accessKey string) (*dto.AccessKey, error)
func (c *AppClient) GetAppUserById(uid string) (*dto.AppUser, error)
```

- `GetAppAccessKey` 调用 `GET /app/accesskey/{url.PathEscape(accessKey)}`。
- `GetAppUserById` 调用 `GET /app/users/{url.PathEscape(uid)}`。
- 空参数在本地返回参数错误，不发请求。

### 3.3 DTO

`dto.AccessKey` 增加 `AppID string json:"appid,omitempty"`，保留 `UID`、`AccessKey`、`Secret`、`Comment`、`CreatedAt`、`UpdatedAt`。新增：

```go
type AppUser struct {
    UID            string `json:"uid"`
    Username       string `json:"username"`
    Nickname       string `json:"nickname"`
    Phone          string `json:"phone,omitempty"`
    IsSuper        bool   `json:"is_super"`
    AccountStatus  int    `json:"account_status"`
    AppPermitted   bool   `json:"app_permitted"`
}
```

`account_status` 为 int，Nauth 约定 1 正常、2 封禁，其他值原样保留。App 客户端不代替业务服务决定 `app_permitted=false` 的放行策略。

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

签名原文严格沿 Nauth `/app/*` 契约，由规范化 URL path、`x-n-ts`、`x-n-nonce` 和排序后的查询/Body 字段组成。签名使用 `hmac.New(sha256.New, []byte(AppSecret))`，输出 32 字节摘要的小写 hex。调用方不复用 nonce，签名错误由 `HTTPError` 透传。

## 5. 统一传输层

`buildHTTPClient` 统一供 `NewAppClient`、现有用户客户端和管理客户端渐进复用。默认超时 5 秒，禁止重定向并返回 `http.ErrUseLastResponse`，恢复标准 TLS 证书校验并移除 `InsecureSkipVerify=true`。支持注入 `HTTPClient`，以及后续可选的短连接、禁用连接复用和禁用 HTTP/2 选项。安全删除等不应自动重试的调用方可注入短连接客户端。

HTTP 请求体、响应体均关闭。客户端不自动重试非幂等请求。GET 结果未知时由调用方按业务资源再次查询。

## 6. 并发与错误模型

`GetUserByToken` 及关联方法改为请求级 Token 变量，不写回共享 `AuthenticationClient.AccessToken` 或 `ClientUser`。AppClient 为不可变配置，单个实例可并发调用，nonce、请求头和签名均为请求局部变量。

提供：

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

非 2xx 响应保留 HTTP status、Nauth 业务 `code`、`message`，不把响应体拼接成不可解析字符串。网络超时、TLS、JSON 解析和本地参数错误使用包级可判断错误。`20132` 表示 AK 不存在，`10002` 表示用户不存在，调用方可按业务码精细处理。

## 7. 向后兼容与破坏性变更

- `NewClient` 和 `NewAdmin` 的导出方法保持兼容，不把 App 域逻辑混入两者。
- `dto.AccessKey` 增加可选 `appid` 字段，旧 JSON 使用方忽略该字段即可。
- `GetUserByToken` 不再修改共享字段，消除数据竞态，调用方不得依赖该副作用读取 Token 或 ClientUser。
- 默认 TLS 校验恢复会拒绝自签名或错误证书。迁移前需为测试环境注入受信任 CA 或显式自定义 Transport，不提供绕过校验的默认开关。
- 统一 HTTPError 改变错误类型但保留原始业务 code/message，调用方应从 `errors.As` 读取结构化字段。

## 8. 数据库变更

**无。** sdk-go 不持有数据库，也不执行迁移。

## 9. TDD 测试计划

测试文件与被测包同目录。先 RED 再 GREEN，再 REFACTOR。覆盖目标不低于 80%。

| 主题 | 关键用例 |
| --- | --- |
| 构造 | 缺 Host/Tenant/AppId/AppSecret，注入 HTTPClient |
| 请求头 | 五请求头存在，nonce 为 32 位小写 hex，时间戳为 Unix 秒 |
| 签名 | path escape、查询排序、Body 排序、HMAC hex 与 Nauth 契约一致 |
| API | App AK/User 路径、DTO 字段、20132/10002 业务码透传 |
| 传输 | 5 秒超时、禁止重定向、TLS 校验、响应体关闭 |
| 并发 | 并发 GetUserByToken 不互相覆盖 Token/ClientUser，AppClient 无 race |
| 错误 | HTTPError 保留 status/code/message，网络与 JSON 错误可区分 |
| 兼容 | NewClient/NewAdmin 既有行为、AccessKey 新 appid 字段向后兼容 |

## 10. 开发计划

| 项目内相对路径 | 计划 | 关联契约 |
| --- | --- | --- |
| `nauth/app_client.go` | NewAppClient、请求头、URL 和方法 | App API |
| `nauth/app_transport.go` | buildHTTPClient、TLS/重定向/超时选项 | 传输安全 |
| `nauth/dto/accesskey.go`、`nauth/dto/app_user.go` | AppID 与 AppUser DTO | DTO 契约 |
| `nauth/client_user.go` | GetUserByToken 请求级隔离 | 并发安全 |
| `common/signature.go` | 移除 fmt.Println，补齐常量时间辅助方法 | 签名安全 |
| 对应被测包目录 `*_test.go` | TDD 与 race/覆盖率测试 | AC 计划 |

## 11. 项目内文档引用

| 文档 | 用途 |
| --- | --- |
| Nauth App 域后端设计 | `/app/*` 路径、请求头、错误码和 DTO 来源 |
| sdk-go `go.mod` | 模块路径 `github.com/netkitcloud/sdk-go` 与 Go 版本 |

## 12. 外部文件

无。
