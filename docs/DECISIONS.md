# Frozen Decisions — system-base

Confirmed by the user on 2026-11-26 ("按推荐方案开工，先做首期内核版").
No TBD remains in phase 1; changing any row is a controlled change to this file.

## Architecture decisions (AD-01 – AD-07)

| ID | Decision | Choice |
| :--- | :--- | :--- |
| AD-01 | Plugin physical form | **(a) In-process modular mounting** — Go modules registered in-process; Go native `.so` plugin package is forbidden |
| AD-02 | Multi-tenancy | **(a) Row-level `tenant_id`** — injected/filtered by the repository layer from the auth context only, never from request parameters |
| AD-03 | Database | **(a) Single PostgreSQL** + `internal/dialect` reserved for future dialects (pagination/upsert/DDL funnelled there) |
| AD-04 | Deployment/session | **(a) Single instance, in-process sessions** — opaque tokens in an in-memory session store |
| AD-05 | Open API auth | **(a) AppKey + HMAC-SHA256** — timestamp ±5min window + nonce replay guard (`internal/security`) |
| AD-06 | File storage | **(b) StorageProvider abstraction, local-disk implementation in phase 1** — MinIO/S3 implementation is phase 3 |
| AD-07 | i18n locales | **zh-CN + en-US** — error-code messages rendered from code + params + locale (`internal/contract`) |

## Stack

- Backend: Go 1.24 (stdlib `net/http` — see Deviations in README), single process
- Frontend: Vue 3 + TypeScript + Vite (`web/`)
- DB target: PostgreSQL; phase-1 runtime/tests use in-memory repositories behind interfaces
- Persistence landed 2026-11-30 (no decision changed): real PG pool (`internal/pgdb`, pgx/stdlib) behind `kernel.Pool`; PG stores for tenants/orgs/users/actions/records (`internal/store/pgstore`), plugin config (`kernel.ConfigStore`), and append-only audit (`audit.PGStore`). Selected by `SYSTEM_BASE_DB_DSN`; unset = in-memory. Sessions remain in-process per AD-04(a) and are NOT persisted. Schema is idempotent startup DDL in `internal/pgdb`.

## Frozen numbers

| Item | Value |
| :--- | :--- |
| Graceful shutdown grace period | 30s |
| Plugin circuit breaker | 5 consecutive panics → auto `Disabled` + `plugin.alarm` event |
| Login lockout | 5 consecutive failures → locked 15min |
| Login failure message | Identical for unknown user and wrong password |
| Runtime log retention (config) | 30d |
| Audit retention (config) | 1095d |
| Timezone | Asia/Shanghai, day boundary 00:00:00 |
| HMAC timestamp window | ±5min |
