# go-gateway

用 Go 写的 HTTP 网关：路由转发、JWT 鉴权、令牌桶限流、熔断、Prometheus 指标、配置热加载。

不是玩具 demo——限流按客户端独立记账，熔断分三态，配置改错不会把网关搞挂。

## 解决什么问题

后端服务多了以后，鉴权、限流、日志、指标这些事不该在每个服务里重复实现一遍。网关统一收口：请求先进网关，做完这些横切逻辑再转发给后端。

```
客户端 --> 网关 --> 后端服务
             |
        限流 / 鉴权 / 熔断 / 日志 / 指标
```

## 架构

```mermaid
flowchart LR
    C["客户端"] -->|HTTP| MW

    subgraph GW["网关"]
        MW["中间件链<br/>日志 · 指标 · 限流 · 鉴权"]
        RT["路由匹配<br/>前缀最长匹配"]
        BR["熔断器<br/>按路由独立"]
        PX["反向代理<br/>权重分流"]
    end

    MW --> RT --> BR --> PX
    PX -->|转发| B1["后端 A"]
    PX -->|转发| B2["后端 B"]
    MW -.->|/metrics| PM["Prometheus"]
```

中间件顺序是有讲究的：日志在最外层，保证被限流拒绝的请求也能记下来；指标在限流之后，统计的才是真实放行的流量。

## 功能与实现

### 限流

每个客户端 IP 一个独立令牌桶（`golang.org/x/time/rate`），后台每分钟清理 3 分钟不活跃的条目，否则 map 会随着扫端口的爬虫无限增长。

超限直接返回 429 加 `Retry-After`，不进入代理逻辑。`Retry-After` 按当前 rps 算攒够一个令牌的真实秒数（向上取整、至少 1 秒），比如 rps=0.5 时返回 2，客户端不用再傻等 1 秒重试又吃 429。

记账用的 IP **默认只认 TCP 对端**，`X-Forwarded-For` 不采信——那个头客户端可以随便写，
无条件采信等于允许「换个假 IP 换个新桶」，每次请求编一个新地址就能彻底绕过限流。
只有网关前面确实挂了可信反代时才打开：

```yaml
trust_proxy: true   # 默认为 false
```

打开后取 `X-Forwarded-For` 里第一个合法 IP（跳过空白与非 IP 的脏值），畸形时回退到 TCP 对端。

### 路由匹配

按前缀最长匹配，且**前缀必须落在路径段边界上**：`prefix: /api` 命中 `/api`、`/api/`、`/api/x`，
但不命中 `/apiary`、`/api-v2/x`。以前直接 `strings.HasPrefix`，这类请求会被静默转发到另一个
后端，日志和指标还挂着 `/api` 标签，事后很难看出转发错了。以 `/` 结尾的 prefix（如 `/public/`）
沿用纯前缀语义，`/` 本身匹配一切，可当兜底路由。回归用例：`go test ./internal/route/`。

### 熔断

按路由独立的三态熔断器：

| 状态 | 行为 |
|---|---|
| 关闭 | 正常放行，累计失败次数 |
| 打开 | 直接返回 503，不再打后端 |
| 半开 | 到期后只放一个请求探测，成功则关闭，失败则重新打开 |

半开只放一个请求，是为了避免后端刚恢复就被积压流量打垮。

探测请求也可能自己挂住（后端 hang、连接不返回）：那种情况 `Success/Failure` 都不会被调到，
老实现会永久卡在半开——既不是 open（`breakersOpen` 数不到），也不是 closed，只能重启进程。
现在从进入半开起算超过 2 个 `open_seconds` 还没结果就再放一个探测。
回归用例 `go test ./internal/middleware/ -run Breaker`：去掉这条兜底会 FAIL 在
「探测挂死后应当再放一个」。

失败判定看响应状态码：5xx 计失败，其余计成功。

路由里不写 `breaker` 时按 5 次失败 / 10 秒窗口兜底，不写 `weight` 时按 1 兜底（写进切片元素，
不是写进遍历副本）。默认值回归用例：`go test ./internal/config/`，两条用例分别验证默认值生效和显式配置不被覆盖。

### 鉴权

JWT 校验只接受 HMAC 系列算法，显式拒绝 `alg=none`——这是最常见的 JWT 降级攻击。校验通过后把 `sub` 写进 `X-User` 头传给后端。

白名单路径（`/health`、`/metrics`、`/public/`）跳过校验。

### 配置热加载

每 2 秒检查配置文件修改时间，变了就重新解析。**解析或校验失败时保留旧配置**，不会因为改错一个字符导致网关挂掉。鉴权参数和限流参数可以热更新，路由表变更需要重启。

限流热更新是**真的换了参数**：`RateLimiter.Update` 会把已在计账的客户端令牌桶一起重建
（只改结构体字段的话，日志说"限流已更新"，实际老客户端还按旧 rps 在 429）。
重建等于清空余额，所以改完配置立刻按新值放行，不用等桶慢慢攒够令牌。
回归用例：`go test ./internal/middleware/ -run TestRateLimiterUpdate`。

同一份坏配置只报一次警：热加载失败时也会记下它的 mtime，否则每个 tick 都判"文件又变了"，
一条写错的配置会每 2 秒刷一行「重新加载失败」把真日志淹掉（实测改前 7 秒 4 条，改后 1 条）。
回归用例：`go test ./internal/config/ -run TestWatchReportsBadConfigOnce`。

### 可观测

| 指标 | 类型 | 说明 |
|---|---|---|
| `gateway_requests_total` | Counter | 按路由与状态码 |
| `gateway_request_duration_seconds` | Histogram | 请求耗时分布 |
| `gateway_breaker_state` | Gauge | 0 关闭 / 1 半开 / 2 打开 |

`/metrics` 不经过限流，否则 Prometheus 抓取会被自己限掉。

## 健康检查

`/healthz` 和 `/metrics` 一样挂在中间件链外面 —— 探针不该被鉴权挡住，也不该占用限流配额：

```bash
$ curl -s http://127.0.0.1:9000/healthz
{"breakersOpen":0,"listen":":9000","routes":2,"status":"ok","uptimeSec":3}
```

**路由表为空时返回 503 + `status:"no-route"`**：进程活着但一条可代理的路由都没有，对上游来说等于不可用，
返回 200 只会让编排系统把流量继续打进来。`breakersOpen` 顺带暴露当前有几个熔断器处于打开状态，
排查「网关整体 5xx」时先看这个数。

## 快速开始

```bash
go mod tidy
go build -o gateway ./cmd/gateway
./gateway -config config/gateway.yaml
```

配置文件里 `routes` 指定前缀和上游地址，示例配置把 `/review` 转发到本地的 `127.0.0.1:8090`。

验证：

```bash
curl localhost:9000/health
curl localhost:9000/metrics | grep gateway_
curl localhost:9000/review/api/reviews          # 无 token 返回 401
```

## 运行效果

以下两图是命令的实际输出（终端渲染）：

<img src="docs/screenshots/startup-auth.png" width="90%">

启动后健康检查返回 200；访问受保护路由不带 token 返回 401，带上 JWT 后转发到后端并返回数据。

<img src="docs/screenshots/ratelimit-metrics.png" width="90%">

400 个并发请求中 105 个通过、295 个被限流拒绝；指标里能看到按路由和状态码聚合的计数。

## 实测数据

400 个并发请求打 `/health`（限流配置 50 rps、burst 100）：

```
200: 106
429: 294
```

后端停掉后连续请求，第 5 次后熔断打开：

```
第 1 次: 502      第 5 次: 502
第 2 次: 502      第 6 次: 503   <- 熔断打开
第 3 次: 502      第 7 次: 503
第 4 次: 502      第 8 次: 503
```

## 已知限制

- 只有前缀匹配（以路径段为边界），不支持正则路由与路径参数
- 限流维度只有客户端 IP，没有按用户或 API Key
- 熔断是进程内的，多实例部署时各算各的（生产环境通常接入 Sentinel 或做集中式统计）
- 没有 TLS 终止，需要前置 Nginx
