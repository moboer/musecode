# M09 菜单配置片：插件声明菜单 → 后端聚合下发 → 前端动态渲染（已实现，待你一句话换上）

结论先行：2026-11-30 按你“先完成功能再优化 UI”的顺序，上面 1–4 步已在工作区做完并实测通过。线上 :18082 还是旧版（5 个插件），没动；GitHub 也没推。你回“换上”我就把新版换到 :18082 并推送，回“先放二期”我就按备份原样恢复。

## 落地情况（2026-11-30 实测）

- 后端：`internal/kernel/plugin.go`（Manifest 加 `Menus` + `MenuItem`：路径/标题/图标/排序/父菜单/权限/前端组件名）；新模块 `internal/modules/m09`（`GET /api/menus`，只聚合已启用插件、按 M02 `Authorize` 过滤）；`demo-echo` 声明菜单 `/demo/echo`（权限 `demo.echo.read`，已在 seed 注册并授权 admin）；`cmd/server/main.go` 注册 m09。
- 前端：`web/src/pages/DemoEcho.vue` + `pages/registry.ts`（组件名→组件）；`router/index.ts` 的 `syncMenus()` 拉菜单、挂路由、插件关闭后自动摘路由；`App.vue` 顶栏按菜单树渲染，登录后、每次切页、插件启停后都同步；`PluginAdmin.vue` 启停后发 `sb:menus-changed` 事件。
- 单元测试：`internal/modules/m09/m09_test.go` 4 项全过（admin 可见、无权限过滤且恰好 1 条审计、关闭后消失、未登录 401）；`go test ./...` 全绿；前端 `vue-tsc + vite build` 通过。
- 活服务验收（测试端口 :18083，旧二进制不动）：admin 调 `/api/menus` 拿到 demo 菜单、无 token 401；浏览器实测登录后顶栏出现“演示回显”、点进页面回显 `{"echo":"hello"}`；在插件管理页点“关闭” demo-b 再关 demo-echo，顶栏菜单当场消失、再访 `/demo/echo` 回到插件管理页、`/api/demo/echo` 回 503；重启用后菜单恢复；全程 0 页面报错。截图在 `~/workspace/system-base-shots/m09/`（01/02/03）。
- 浏览器实测中发现并已修的 1 个真问题：第一版只在切页时同步菜单，在插件管理页点“关闭”后菜单不消失（路由没变），已改成启停事件同步 + 失效路由回退。
- 改动前备份在 `~/workspace/backups/m09-pre-20261130/`（改的 5 个文件 + 旧 webui/dist），可原样恢复。

## 今天代码的实查结果（2026-11-26 对着代码核过）

已实现、是真的：
- 插件 = 一份声明 + 一组路由：`internal/kernel/plugin.go` 的 `Plugin` 接口（`Manifest()` + `Routes()`）；内核是唯一入口，插件已关闭请求直接回 503、已卸载回 404，插件代码不执行；M01 的 DAG 保护实测过（关 `demo-echo` 被拒，code 1005，点名下游 `demo-b`）。
- 前端公共支撑是内核给的：登录拿 token 后，后端从 token 解析租户和用户（前端传的 `tenant_id` 一律不信）；响应走 M05 统一信封；前端构建产物 embed 进二进制同源 serve，`:18082` 一个地址全包，无跨域。

只铺了轨道、没接通：
- `web/src/router/index.ts` 已有 `mountPluginRoute` / `unmountPluginRoutes`（`addRoute` / `removeRoute` 运行时挂载、摘除），但**没人调用**；仅有的登录页、插件管理页是静态 import。
- `web/src/App.vue` 顶栏菜单是硬编码的一条“插件管理”链接，不是按菜单树渲染的。
- `kernel.Manifest`（`plugin.go`）只有 ID / 版本 / 依赖 / 权限 / 配置 Schema，**没有菜单、页面声明字段**；没有任何 `GET /api/menus` 接口。

## 补齐方案（五步，一步都没落地，都是新增）

1. **Manifest 加菜单声明**：每个插件在 `Manifest()` 里多声明一段——页面路径、菜单标题、图标、排序、父菜单、看这个菜单需要的权限（复用 M02 已有的 `Permissions` 字段格式，如 `plugin.manage`）。
2. **内核聚合菜单树**：M01 或新增 M09 聚合所有已启用插件的菜单声明成一棵树——已关闭 / 已熔断的插件自动不出现，不用前端再判断。
3. **下发接口 `GET /api/menus`**：前端登录后调一次；后端按当前用户角色权限过滤（复用 `internal/modules/m02/iam.go` 的 `Authorize`：未登记动作默认拒绝、拒绝写 1 条审计——这条机制已实现并有测试，不用重写）。
4. **前端照单渲染**：侧边栏按菜单树生成；每个页面调现成的 `mountPluginRoute` 挂路由；组件从插件页面注册表按名取，不写死 import。
5. **管理员可改（M09 完整形态，可放后一步）**：菜单配置页改标题 / 图标 / 排序 / 显隐 / 绑角色，存回后端，下次拉取生效。先做 1–4，管理员改配置页可单独立项——不把它绑进这片，免得一次做大。

## 验收（用 demo 插件当场验证，不用等二期真模块）

- 给 `demo-echo` 加一条菜单声明（页面 `/demo/echo`，权限 `demo.echo.read`，先在 M02 注册该动作并给 admin 授权）。
- 登录后侧边栏出现 demo 菜单，点进去页面正常；关掉 `demo-echo` 后菜单消失、路由摘除、再调 `/api/demo/echo` 回 503——三层自动一致，不用改前端代码。
- 再加一条反向验收：没 `demo.echo.read` 权限的账号登录，菜单里看不到它，直接访问路由被拦（走 `Authorize` 默认拒绝 + 审计）。

## 范围与不做的事

- 不改内核插件加载、DAG、熔断、M02 会话与 RBAC 模型；不碰 AD-01 / AD-03 / AD-05 的冻结结论。
- 不做主题（M08）、不做动态列配置（先只做菜单 + 页面挂载，列表字段显隐另议）。
- 演示用 `demo-echo` / `demo-b`，不动 M01 / M02 / M12 的生产插件；做完截图前后对比给你看，服务仍在 `:18082`。

## 请你定的一句话（2026-11-30 更新）

回“换上”我就把新版换到 :18082（替换二进制、重启服务、复验探针/登录/菜单）并推到 GitHub system-base 分支；回“先放二期”就按备份原样恢复，菜单片继续挂在 M09 里。管理员改配置页（第 5 步）仍单独立项，不在这次里。
