# sbx — Sandbox API Service

The auth, tenancy, and limits layer that sits in front of sandboxes. Users sign in through
an OAuth2 authorization-code flow against Ory Hydra and call the API with Hydra-issued
RS256 JWTs. Projects are the tenancy unit — a project is shared by many users and every
member has full access — and each project carries a plan defining a request rate limit and
a concurrent-sandbox quota, both enforced on every relevant request. 
No compute is provisioned. This is a control plane, not an orchestrator.

Design decisions are in [`DESIGN.md`](DESIGN.md).
`api/openapi.yaml` is the contract, enforced at runtime by a request-validator.

## Setup

```bash
make compose-up   # builds the image, starts postgres/redis/hydra/api, runs migrations
make smoke        # {"status":"ok"} then {"status":"ready"}
make test         # full suite against real Postgres and Redis via testcontainers
```

`make compose-up` waits until the `api` container reports healthy, which is proof the whole
path worked: `api` depends on Postgres, Redis and Hydra being healthy *and* on the one-shot
`migrate` job exiting 0.

Then get a token from the real login flow:

```bash
open http://localhost:8080/auth/login   # log in as foo@bar.com / foobar, approve consent
```

The callback responds with JSON — `{access_token, token_type, expires_in, refresh_token,
user}` — rather than setting a cookie, precisely so the token can be pasted into curl.

## Configuration

Environment only, parsed into one struct and validated at boot: every problem is reported
at once, and a missing required variable fails boot rather than defaulting to a zero value.

| Variable | Default | Notes |
|---|---|---|
| `PORT` | `8080` | Must be positive. |
| `DATABASE_URL` | — | Required. `postgres://e2b:e2b@localhost:5432/e2b?sslmode=disable` |
| `REDIS_URL` | — | Required. `redis://localhost:6379` |
| `DB_MAX_CONNS` | `20` | Pool ceiling per replica. Must be positive. Sized against replica count, so it belongs in deployment config. |
| `DB_MIN_CONNS` | `2` | Pool floor per replica. Must not be negative, and must not exceed `DB_MAX_CONNS`. |
| `HYDRA_PUBLIC_URL` | — | Required. Browser-facing base for the authorize redirect; must be reachable from the *user's* browser. |
| `HYDRA_ISSUER` | — | Required. Compared to the `iss` claim by exact string match. `http://localhost:4444`, **no trailing slash**. |
| `HYDRA_JWKS_URL` | — | Required. Fetched by this service: `http://hydra:4444/.well-known/jwks.json` inside compose. |
| `HYDRA_TOKEN_URL` | — | Required. Fetched by this service: `http://hydra:4444/oauth2/token` inside compose. |
| `OAUTH_CLIENT_ID` | — | Required. |
| `OAUTH_CLIENT_SECRET` | — | Required. |
| `OAUTH_REDIRECT_URL` | — | Required. Must match the client's registered redirect URI: `http://localhost:8080/auth/callback`. |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error`. An unrecognized value falls back to `info` rather than failing boot. |
| `RATE_LIMIT_USER_RPM` | `300` | Per-user bucket refill, all `/v1/*`. Must be positive. |
| `RATE_LIMIT_USER_BURST` | `150` | Per-user bucket capacity. Must be positive. |
| `RATE_LIMIT_IP_RPM` | `20` | Per-IP bucket refill, `/auth/*` only. Must be positive. |
| `RATE_LIMIT_IP_BURST` | `10` | Per-IP bucket capacity. Must be positive. |
| `TRUSTED_PROXY_HOPS` | `0` | How many reverse proxies sit in front. `0` ignores `X-Forwarded-For` entirely and keys the IP limiter on `RemoteAddr` — correct for this compose stack. |

Per-project rate limits and the concurrency quota are **not** configuration: they come from
the project's plan row (`free`: 3 concurrent sandboxes, 60 rpm, burst 30; `pro`: 50, 600,
300). To try `pro`:

```bash
docker compose exec -T postgres psql -U e2b -d e2b -c \
  "UPDATE projects SET plan_id = 'pro' WHERE id = '<project-id>';"
```

## The curl tour

```bash
export TOKEN=<access_token from the callback response>

# who am I
curl -s localhost:8080/v1/me -H "Authorization: Bearer $TOKEN"

# create a project (defaults to the free plan) and keep its id
PROJECT=$(curl -s -X POST localhost:8080/v1/projects \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"demo"}' | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')

# project detail, including the effective plan limits
curl -s localhost:8080/v1/projects/$PROJECT -H "Authorization: Bearer $TOKEN"

# create a sandbox (both fields optional: template defaults to "base", metadata to {})
SANDBOX=$(curl -s -X POST localhost:8080/v1/projects/$PROJECT/sandboxes \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"template":"base","metadata":{"purpose":"demo"}}' \
  | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')

# list them, optionally filtered by state; the response is {data, next_cursor}
curl -s "localhost:8080/v1/projects/$PROJECT/sandboxes?state=running&limit=50" \
  -H "Authorization: Bearer $TOKEN"

# hit the quota: free allows 3 concurrent sandboxes and one already exists,
# so expect 201 201 409 409
for i in 1 2 3 4; do
  curl -s -o /dev/null -w "%{http_code}\n" -X POST \
    localhost:8080/v1/projects/$PROJECT/sandboxes \
    -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d '{}'
done

# stop one — a state transition, not a row delete, and idempotent:
# the second call returns 200 with the same stopped_at, not an error
curl -s -X DELETE localhost:8080/v1/sandboxes/$SANDBOX -H "Authorization: Bearer $TOKEN"
curl -s -X DELETE localhost:8080/v1/sandboxes/$SANDBOX -H "Authorization: Bearer $TOKEN"

# rate-limit headers ride along on every rate-limited route
curl -s -D - -o /dev/null localhost:8080/v1/projects -H "Authorization: Bearer $TOKEN" \
  | grep -i 'x-ratelimit\|x-request-id'
```

Errors always come back in one envelope — `{"code", "message", "request_id"}` — and
`request_id` is echoed in the `X-Request-Id` header and attached to every log line for that
request.

### Sharing a project

`POST /v1/projects/{id}/members` takes the email of an **already-provisioned** user (no
invite flow), and the Hydra fixture ships one test user, so seed a second one directly:

```bash
docker compose exec -T postgres psql -U e2b -d e2b -c \
  "INSERT INTO users (id, external_id, email)
   VALUES (gen_random_uuid(), 'demo-second-user', 'second@example.com')
   ON CONFLICT (external_id) DO NOTHING;"
```

```bash
# add them — 201 the first time, 200 if they were already a member
curl -s -X POST localhost:8080/v1/projects/$PROJECT/members \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"email":"second@example.com"}'

curl -s localhost:8080/v1/projects/$PROJECT/members -H "Authorization: Bearer $TOKEN"
```