# system-base — Microkernel Pluggable Base (Phase 1)

A business-agnostic base system built from the *System Base Architecture PRD
(microkernel + pluggable foundation)*: a minimal non-unloadable kernel plus
pluggable foundation modules. Phase 1 delivers the kernel and the first
modules, working and tested. **No business logic lives here.**

## Frozen decisions

Full record: [docs/DECISIONS.md](docs/DECISIONS.md). Summary:

| ID | Choice |
| :--- | :--- |
| AD-01 | (a) In-process modular plugin mounting (no Go `.so` plugins) |
| AD-02 | (a) Row-level `tenant_id`, from auth context only |
| AD-03 | (a) Single PostgreSQL + dialect layer reserved |
| AD-04 | (a) Single instance, in-process sessions |
| AD-05 | (a) AppKey + HMAC-SHA256 (±5min, nonce anti-replay) |
| AD-06 | (b) StorageProvider interface, local-disk impl (S3/MinIO in phase 3) |
| AD-07 | zh-CN + en-US |

Frozen numbers: shutdown grace **30s** · circuit breaker **5** consecutive
panics → auto-disable + alarm · login lock **5** failures / **15min** ·
runtime log retention **30d** (config) · audit retention **1095d** (config) ·
timezone **Asia/Shanghai**.

## Layout

```
cmd/server/            wiring: kernel + M01 + M02 + M12 + demo plugins, fail-fast, :8080
internal/kernel/       lifecycle, registry, DI container, router, EventBus,
                       panic recovery, SafeGo, circuit breaker, secret-redacting logger
internal/contract/     M05 skeleton: response envelope + error-code i18n registry
internal/audit/        M06: append-only audit store (no update/delete API)
internal/modules/m01/  plugin manager REST API
internal/modules/m02/  tenants / org tree / users / sessions / RBAC / licensing hooks
internal/modules/m12/  /health/live, /health/ready, /health/diag
internal/security/     password hashing + HMAC signing/verify
internal/license/      LicenseVerifier: ed25519 impl + dev verifier
internal/dialect/      PostgreSQL dialect (pagination, upsert)
internal/storage/      StorageProvider + local-disk impl
internal/demo/         demo-echo, demo-b (depends on demo-echo), demo-panic
internal/webui/        embedded frontend placeholder (dist/index.html, checked in)
web/                   Vue 3 + TS + Vite frontend scaffold
```

## Run

```bash
export PATH=$HOME/workspace/tools/go/bin:$PATH
go build -o /tmp/system-base ./cmd/server
/tmp/system-base            # listens on :8080, SYSTEM_BASE_ADDR overrides
```

Seed data: tenants `t1`/`t2`, user `admin` / `admin12345` (tenant t1),
records `rec-t1` (t1) and `rec-t2` (t2).

Startup is **fail-fast**: DB ping + license verification run before the port
is opened; on failure the process exits with a clear error and never listens.
`SIGINT`/`SIGTERM` triggers graceful shutdown: stop accepting, drain within
30s, stop plugins in reverse dependency order.

## Test

```bash
go build ./... && go vet ./... && go test ./...
```

21 tests, all passing at delivery. Acceptance criteria are 1:1 automated
tests, including:

- `TestM01_AC1_DisableUpstreamRejectedWithDependents` — disabling plugin A
  while enabled B depends on it is rejected, returns `[demo-b]`, states unchanged
- `TestM01_AC2_DisabledPluginAPI503AndZeroWrites` — disabled plugin API
  returns 503, zero writes, stored data preserved; uninstalled returns 404
- `TestM02_AC1_UnregisteredActionDeniedForAdminWithOneAudit` — unregistered
  action denied for everyone incl. admin, exactly 1 audit record
- `TestM02_AC2_CrossTenantRecordNotFound` — tenant A token + tenant B record
  ID returns not-found, zero leakage
- Plus: login lockout 5/15min, identical login error messages, password-change
  and tenant-disable session invalidation, circuit breaker, HMAC window/nonce/
  signature, ed25519 license verify, audit redaction.

## API (phase 1)

| Method & path | Description |
| :--- | :--- |
| `GET /` | Embedded frontend placeholder (build steps inside) |
| `GET /health/live` | Liveness, anonymous, process only |
| `GET /health/ready` | Readiness, dependency checkers, cached, anonymous |
| `GET /health/diag` | Diagnostics, Bearer token required, per-plugin/dependency UP/DEGRADED/DOWN |
| `POST /api/auth/login` | `{username, password}` → `{token}` (envelope) |
| `GET /api/iam/records/{id}` | Tenant-filtered record read (Bearer) |
| `GET /api/plugins` | List plugins with state + panic counts |
| `POST /api/plugins/{id}/enable\|disable\|uninstall` | Lifecycle; disable/uninstall of an upstream plugin with enabled dependents → `409`, code `1005`, affected list in `reason` |
| `GET/PUT /api/plugins/{id}/config` | Per-plugin config; `OnConfigChange` callback fires |
| `GET /api/plugins/{id}/circuit` | Circuit-breaker status |
| `GET /api/demo/echo?q=x` | Demo plugin A |
| `POST /api/demo/b/write` | Demo plugin B (depends on demo-echo) |

Response envelope (M05): success `{"code":0,"data":...}`; failure
`{"code":<n>,"data":null,"target","reason","next_action","help_article_id?"}`.
`reason` is rendered from the error-code registry in the request locale
(`X-Locale` / `Accept-Language`, zh-CN default). Internal errors never leak
stack traces or SQL.

## Frontend

```bash
cd web && npm install && npm run dev     # dev server, proxies /api to :8080
npm run build                            # type-check + build to web/dist
```

Pages: Login, PluginAdmin (list + enable/disable/uninstall). The router
exposes `mountPluginRoute` / `unmountPluginRoutes` built on Vue Router
`addRoute`/`removeRoute` for plugin UI hot-mounting. The Go binary serves an
embedded placeholder at `/` until `web/dist` output is copied into
`internal/webui/dist/`.

## Roadmap

- **Phase 2**: M03 Open API governance (AppKey registry, quotas, DTO
  whitelist), M04 communication bus (WS/SSE abstraction — the basestation
  work is the reference), M07 dynamic config/feature flags/dict UI, M09 menu
  + full i18n management, real PostgreSQL pool + migrations behind the
  existing interfaces.
- **Phase 3**: M08 theme engine, M10 notification center, M11 file cabinet
  (S3/MinIO provider) + drafts, M13 extensibility (hooks/webhooks),
  Redis-backed sessions if multi-instance is ever approved (AD-04 change).

## Deviations (honest list)

1. **Stdlib `net/http` instead of Gin/GORM.** The PRD's example stack named
   Gin-style frameworks, but phase 1 was built dependency-free on the Go
   standard library (zero external modules — `go.mod` has no requires).
   Routing, envelope and middleware are hand-rolled behind the same
   interfaces, so swapping in Gin later touches `internal/kernel` only.
2. **In-memory repositories.** PostgreSQL is the target (AD-03), but phase 1
   runs/tests against in-memory implementations behind interfaces, with the
   PostgreSQL dialect implemented in `internal/dialect`. No live PG is
   required to run or test. The kernel `Pool` is a `MemoryPool` marker impl.
3. **Password hashing** uses iterated SHA-256 (10,000 rounds) with per-user
   salt from the stdlib, instead of bcrypt/argon2 (which need `x/crypto`).
   Acceptable for phase 1; swap before production.
4. **License** ships a real ed25519 verifier plus a `DevVerifier` used by
   `cmd/server` in phase 1 — production wiring must inject a real license.
5. **Frontend not built in this environment** — source is complete and
   consistent; `npm install` was not run (see build steps above). The
   backend serves the checked-in placeholder instead.
6. M05/M06 are skeletons at phase-1 depth: error-code registry is in-memory
   (no online override UI yet), audit is append-only in-memory (no
   persistence/rotation yet).
