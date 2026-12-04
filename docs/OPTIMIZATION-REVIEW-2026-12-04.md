# system-base 评估优化报告（按 2026-12-04 五条开发准则）

日期：2026-12-04。范围：`~/workspace/system-base` 全部 Go 代码。
口径：准则 1、2 是目标杆而非字面必达；本文所有数字均为实测（同一台机器、同一命令口径），没有 100 倍的地方如实写没有。
环境：go1.24.11，AMD EPYC 9D25，benchmark 统一 `-benchtime 100000x`，GOMAXPROCS=4。

---

## 1. 基线（优化前实测）

代码规模（本轮开始时）：总 3628 行（生产 2886 / 测试 742），测试函数 29 个。
全量测试 `go test ./...` 约 2.0s（含编译缓存命中）；`go test -race ./...` 全过，58.8s（含首次竞态编译）。

热点 benchmark 基线（本轮新增 `*_bench_test.go`，文件留存于 kernel/audit/m02/m09 四个包）：

| 热点 | 基线 ns/op | B/op | allocs/op |
|---|---|---|---|
| 内核路由分发 ServeHTTP → demo echo（端到端） | 4229 | 3104 | 32 |
| EventBus Publish（3 订阅者） | 270.3 | 56 | 3 |
| EventBus Publish（无订阅者） | 33.88 | 0 | 0 |
| 审计 Append（内存 Store） | 1295 | 1048 | 2 |
| M02 Authorize（已授权路径） | 50.44 | 0 | 0 |
| 会话校验 Authenticate | 48.46 | 0 | 0 |
| 登录 Login（含密码哈希校验） | 1,771,714 | 320,456 | 10006 |
| M09 菜单聚合（GET /api/menus 处理器级） | 5757 | 8203 | 30 |

基线即暴露两个异常：Login 每次分配 320KB / 10006 次（哈希循环每轮把摘要数组赋给堆切片，10000 轮各逃逸一次，32B×10000 与实测吻合）；ServeHTTP 每请求取写锁、整表复制、线性扫描。

## 2. 边界与逻辑漏洞排查（逐项结论）

### 已修复（均带回归测试，测试名可查）

| # | 问题 | 修复 | 证据 |
|---|---|---|---|
| F1 | `security.Verify`（HMAC 防重放）在**验签之前**就记录 Nonce：任意人用错签名即可烧掉合法客户端的 Nonce（DoS）；且 Nonce 表**永不清理**，无限增长 | 先验签、后记 Nonce；每次 Verify 清理超过 ±5min 窗口的条目（过期条目的重放会被时间戳检查拒绝，清理安全） | `TestVerify_BadSignatureDoesNotBurnNonce`、`TestVerify_NonceStorePrunesAfterWindow` |
| F2 | 登录时序侧信道：未知用户直接短路、**不跑密码哈希**，响应时间可枚举账号是否存在（错误文案一致也挡不住计时） | 未知用户走 `security.DummyVerify` 燃烧等量哈希工作 | 代码结构修复（计时不可单测断言）；错误文案一致性由原有测试保证 |
| F3 | 用户名大小写/空格绕过锁定：`byName` 与失败计数按原始字符串键控，"ADMIN"/" admin "是另一把钥匙；且大小写变体账号可并存 | `normalizeUsername`（TrimSpace+ToLower）统一用于注册、Load、登录、计数与锁定键 | `TestLogin_CaseVariantsShareLockout`、`TestLogin_CaseInsensitiveSuccess` |
| F4 | Login/CreateUser/ChangePassword **全程持 Service 大锁做 ~10000 轮哈希**（约 1.8ms），期间所有会话校验、Authorize、菜单聚合全部阻塞 | 哈希移出锁外：锁内快照 → 锁外校验 → 锁内复验（账号仍存在、未禁用、哈希未变、租户未停用），原有失败计数/锁定语义不变 | `TestService_ConcurrentUse`（并发登录+校验，供 -race 压测）；原有 m02 全部测试不变全过 |
| F5 | `GetRecord` 返回仓储内部 `*Record` 活指针，调用方可绕过 Repository 篡改/竞态租户数据 | 返回副本 | `TestGetRecord_ReturnsCopy` |
| F6 | 内核 DAG 检查 TOCTOU：Disable 的下游检查与状态迁移在两次加锁之间，下游可在此间隙被 Enable，形成"已启用插件压在已关闭依赖上"；Uninstall 期间插件可被重新 Enable 后又被删注册；Enable 无重入保护可双重 Start | 检查+迁移单次持锁原子完成，状态先翻转再调 Stop（新请求立即 503）；Uninstall 置 `removing` 标志，期间 Enable 被拒；Enable 置 `starting` 标志防双 Start | `TestKernel_ConcurrentDispatchAndLifecycle`（分发与生命周期并发搅动 + 搅动后 DAG 拒绝仍成立）；M01/M09 原有 AC 测试全过 |
| F7 | 熔断计数在人工重新 Enable 后不清零：熔断过的插件重新启用后第 1 次 panic 即再次熔断（旧计数已达阈值），与"连续 5 次"冻结语义不符 | Enable 成功时清零计数（成功请求本来就会清零，见 invoke 的 resetPanics） | 代码修复；`TestKernel_CircuitBreakerAfter5Panics` 仍过 |
| F8 | `Manifest.ConfigSchema` 从未被校验：配置 PUT 可存任意类型（类型污染），插件用到时才爆 | `Kernel.SetConfig` 按 Schema 校验：未声明键拒绝、类型不符拒绝；无 Schema 的插件行为不变 | `TestKernel_ConfigSchemaValidation` |
| F9 | HTTP JSON body 无大小限制（登录、配置 PUT、卸载三处解码点） | 统一收口 `contract.DecodeJSON`，1MiB 硬上限（io.LimitReader） | 代码修复；三处调用点已全部切换 |
| F10 | 路由分发：每请求写锁 + 全表切片复制 + 线性扫描 + match 失败也分配 vars map | `sync.RWMutex`（全部只读路径改 RLock）+ (Method, 首段) 路由索引 + 两段式 match（字面量不匹配零分配）；参数型首段走 fallback 列表保持语义 | benchmark 见 §3；kernel/m01/m09 测试全过 |

### 排查后确认没问题（逐项）

- **竞态（现有代码）**：优化前后各跑一轮 `go test -race ./...`，均无 DATA RACE 报告；第二轮包含本轮新增的并发压力测试（内核分发×生命周期搅动、M02 并发登录/校验/授权）。
- **租户隔离逐项**：内存仓储 `GetRecord`/`ListRecords` 均按鉴权上下文 `TenantID` 过滤（AC-2 有测试）；pgstore 全部 SQL 参数化（`$n` 占位，无字符串拼值；表名/列名只来自代码内常量与 dialect）；全仓 grep 确认**没有任何地方从请求参数读 tenant_id**（m02 handler 明确注释并忽略 query 的 tenant_id；demo 的 `q` 参数与租户无关）。PG 集成测试 `TestPG_CrossTenantIsolation` 对活库通过。
- **会话失效覆盖**：改密（ChangePassword）、停用用户（DisableUser）、停用租户（DisableTenant）三处均遍历删除该主体全部会话；全部鉴权入口（m02 记录接口、m09 菜单、m12 diag）都只走 `Authenticate(token)` 一条路，无旁路。
- **Token 随机源**：`security.NewToken` 与密码盐均用 `crypto/rand`（32B / 16B），不可预测。
- **Panic Recovery 覆盖**：插件 Init/Start/Stop/Uninstall 全部经 `SafeCall`；HTTP 经 kernel.invoke；后台 worker 经 `SafeGo`；EventBus 每个订阅者独立 recover，一个订阅者 panic 不传染其他订阅者和 Publish 调用方（代码核查）。
- **熔断恢复语义**：成功调用清零连续计数（invoke 的 resetPanics）；熔断后置 Disabled 并发 `plugin.alarm` 事件；无半开状态——恢复靠人工 Enable（F7 后计数从 0 起）。
- **Fail-Fast 真不监听**：实测坏 DSN 启动 → 打印 fail-fast 错误、退出码 1、:18083 端口从未监听（curl 确认）。main 与 kernel.Listen 均在 Validate 通过后才 Listen。
- **PG Load 并发**：`Service.Load()` 持锁灌入，且只在 main 启动、对外监听之前调用一次，运行期无并发 Load。
- **输入边界**：路由按段数精确匹配，空段/超长段只会 404；`dialect.Paginate` 对 page<1、size<1 有钳制（当前尚无 HTTP 分页接口，此为方言层结论）；路径参数缺失时 PathValue 返回空串，handler 按未找到处理。
- **优雅停机强杀路径**：main 在 30s 宽限（冻结值）后无论 drain 是否完成都继续执行 kernel.Shutdown，插件按依赖逆序 Stop，池关闭——不会无限等。

### 残留问题（未修，列入 §6 待决）

会话无过期时间、attempts/lockedTil 按用户名留条目、PersistErr 不对外暴露、EventBus 同步阻塞语义、Stop 不响应 ctx、存量大小写变体账号、M12 探针互斥串行化——详见 §6，均附理由（要么需要用户给数值/拍板，要么是冻结决策的固有代价）。

## 3. 性能优化（同口径复测）

| 热点 | 优化前 | 优化后 | 倍数 | 说明 |
|---|---|---|---|---|
| Login | 1,771,714 ns/op，320,456 B，10006 allocs | 1,385,444 ns/op，453 B，6 allocs | **1.28×** 时间；**707×** 内存；1668× 分配次数 | 哈希循环零分配化（双数组乒乓 + 复用 hasher）。**迭代次数 10000 未动**，摘要与旧实现逐字节等价（`TestHash_MatchesLegacyAlgorithm` 对照旧算法验证，PG 里已存的哈希不受影响） |
| ServeHTTP → echo（端到端） | 4229 ns/op，3104 B | 3504 ns/op，2864 B | 1.21× | 索引+RLock+零分配 match。归因：优化后纯分发（空 handler、带 {id} 参数）实测 766.6 ns/op（此基准为优化后新增，无优化前对照，不编数），端到端其余是测试记录器与 echo 的 JSON 编码 |
| 审计 Append | 1295 ns/op | 1001 ns/op | 1.29× | 脱敏检查由手写 rune 匹配换成 strings.Contains(ToLower) |
| Authenticate | 48.46 | 46.78 | 1.04× | 本就在噪声带，原实现已是单次 map 查找 |
| Authorize | 50.44 | 50.38 | 1.00× | 无变化：已是锁内两次 map 查找，没有可砍的 |
| EventBus Publish（3 订阅） | 270.3 | 291.5 | 0.93× | 无变化（噪声内）：原实现已是 RLock 复制后逐个 recover 调用，未动 |
| M09 菜单聚合 | 5757 ns/op，8203 B | 5765 ns/op，8203 B | 1.00× | **无收益且不强求**：成本在逐项 Authorize + JSON 编码；给菜单结果加缓存会破坏 M09 AC-2 的既定语义（无权限项的每次过滤必须恰好写 1 条审计），缓存与该 AC 不可兼得，保留语义 |

另外一项结构性收益（单线程 benchmark 测不出，不编数字）：F4 后登录不再持锁做哈希，并发登录时 Authenticate/Authorize 不再被每个登录阻塞约 1.4–1.8ms；已由并发压力测试在 -race 下验证正确性，吞吐收益未单独做混合负载量化。

**关于数量级**：本轮没有 100 倍的时间优化空间——热点里最慢的 Login 是被安全参数（10000 轮哈希）主导的，那部分按准则不许削弱；唯一的数量级变化是 Login 的内存分配（320KB → 453B，707×）。其余热点基线已在百纳秒级，索引化只值 1.21×，如实报告。

## 4. 砍代码（精简轮）

规模对账（行数，含注释）：

| | 本轮开始 | 本轮结束 | 变化 |
|---|---|---|---|
| 生产代码 | 2886 | 3025 | +139 |
| 测试+基准代码 | 742 | 1276 | +534 |
| 总计 | 3628 | 4301 | +673 |
| 测试函数 / 基准 | 29 / 0 | 38 / 10 | +9 / +10 |

精简实际删掉的（逐项可查）：
- `audit` 手写 `containsFold`（约 30 行 rune 匹配）→ strings 标准库 3 行：audit.go 122 → 92 行。
- `dialect` 自写 `join` → `strings.Join`：dialect.go 53 → 45 行。
- `pgstore.LoadAll` 五段近乎相同的 Query/Scan/Err 样板 → 泛型 `queryAll` 助手：pgstore.go 222 → 201 行（净 −21，含助手新增）。
- m02 的 `json.go` 整文件删除（10 行），m01/m02 各自的本地 decode 包装删除，统一到 `contract.DecodeJSON` 一处。
- `cmd/server/main.go` 删除无用 `var _ = time.FixedZone(...)` 死代码（3 行）。
- 合计约 **86 行**重复/死代码被删除或收口。

为什么总数反而涨：+534 行是本轮交付物本身（4 个 benchmark 文件 + 3 个回归测试文件）；生产 +139 是修复净增（路由索引、Schema 校验、登录三段式、Nonce 清理、PluginInfo 命名类型等约 +225 行）减去精简的 −86。**没有为凑比例删任何可读性或测试**；明确保留的两处"重复"：m12 的本地 writeJSON（探针端点按设计不走统一信封，强行收口反而错）、各插件 Manifest/生命周期空方法样板（显式优于抽象基类，插件作者照着抄即可）。

精简后验证：`go build ./...`、`go vet ./...`、`gofmt -l` 全净；`go test -count=1 ./...` 全过（3.6s）；对外行为不变（全部既有 AC 测试未改一字）。

## 5. 方案复审（假设从零重来）

| 大选择 | 结论 | 理由 |
|---|---|---|
| stdlib 而非 Gin/GORM | **保留** | 全系统约 30 条路由，stdlib + pgx/stdlib 驱动已覆盖；分发实测 767 ns/op，换框架不会动业务指标；GORM 的隐式查询恰与"Repository 层强制租户过滤"的显式设计相冲。代价（手写路由/解码）已用索引与 contract 收口消化 |
| 进程内插件（AD-01(a)，冻结） | **保留** | 一方插件前提下，Panic Recovery + 熔断 + SafeCall 已圈住爆炸半径；进程外/WASM 的隔离收益只在跑不可信三方插件时才值回重做成本——那正是 AD-CONFLICTS 草稿里等用户裁的 AD-01 B，不在本轮擅动范围 |
| 内存工作集 + PG 写穿（Load + write-through） | **保留，但欠一笔账** | 读路径零 DB 往返、测试可密封（无 DSN 全绿）、PG 集成测试对活库 4/4 过。欠账是写穿失败的语义：内存已改、库未落盘，只 latch 在 PersistErr 无人看（见 §6-2）。从零重来仍选此形态，但会先把失败暴露做完 |
| 进程内会话（AD-04(a)，冻结） | **保留，缺 TTL** | 单实例前提下没有分布问题；真正缺的不是 Redis 而是过期策略（§6-1）。多实例一旦成为真实需求，这是第一个要推翻的点，与 AD-04 裁定绑定 |

打磨：gofmt 全净、go vet 全净；本轮顺手统一了错误包装（pgstore fail 分段）、命名（PluginInfo 取代三处匿名结构体）、包注释（各包均有 doc comment）；冻结数值与 AD 决策一字未动。

## 6. 待用户拍板清单

1. **会话 TTL**：当前会话永不过期、sessions 表随登录只增（注销/失效才删）。需要一个数值才能修——建议对齐 DMCS A-03 的 7200s，或另定。定了我就加过期校验 + 惰性清理。
2. **PersistErr 暴露**：写穿失败目前只 latch 在 Service 内。建议把 PersistErr 接入 M12 diag 输出 + 首次失败打 ERROR 日志（不动 API 形状，只加 diag 字段）。同意即做。
3. **存量大小写变体账号**：F3 归一化后，若 PG 里已有 "Admin"/"admin" 两行，byName 后加载者胜。建议加 `lower(username)` 唯一索引并存量去重——涉及 schema 变更，等你点头。
4. **EventBus 同步语义**：慢订阅者会阻塞 Publish 调用方（panic 已隔离）。若未来有慢消费者场景，需裁定是否改异步队列（会改变投递时序语义）。
5. **菜单聚合的审计语义**（知会项）：M09 AC-2 规定每次菜单过滤对无权限项写 1 条审计，这使菜单聚合天然不可缓存、且高频拉菜单会产生审计写入。当前量级无感；若将来菜单接口 QPS 上去，需要在"审计完整性 vs 写入量"之间重新裁一次。

## 7. 最终验证（全部实测）

- `go build ./...` ✅；`go vet ./...` ✅；`gofmt -l .` 无输出 ✅
- `go test -count=1 ./...` ✅ 全过（3.6s，38 个测试函数）
- `go test -race -count=1 ./...` ✅ 全过（8.1s），无 DATA RACE
- PG 集成测试（对 :18082 同一活库，唯一前缀、自清理）：`TestPG_IAMWriteThroughAndReload` / `TestPG_CrossTenantIsolation` / `TestPG_AuditAppendAndRead` / `TestPG_PluginConfigRoundTrip` 4/4 PASS
- 新二进制冒烟（:18083，与 :18082 隔离）：内存模式 live/ready UP、登录发 token、GET /api/menus 返回 demo 菜单、关 demo-echo 被 DAG 拒（409）、关 demo-b 后关 demo-echo 成功且 echo 接口 503；PG 模式日志确认 `persistence: PostgreSQL`、live UP、登录与菜单正常；坏 DSN 启动退出码 1 且不监听
- 冒烟后 :18083 进程已关闭（curl 确认无响应）；:18082 systemd 服务全程未动，结束时复查仍 UP
