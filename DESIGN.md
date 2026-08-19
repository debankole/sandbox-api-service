# Design notes

The decisions in this service that were not obvious, and why they went the way they
did. Not a walkthrough of the API — that is in `README.md`.

## Code organization

Dependencies only ever point **inward**. This is ports and adapters: `domain` is the core
and does not know anything else exists, the service packages wrap it with use cases and
declare the ports they need, and the adapters on the outside implement those ports.

| Ring | Packages | Imports from this module |
|---|---|---|
| core | `domain`, `limits` | nothing at all |
| use cases | `auth`, `project`, `sandbox` | `domain` |
| adapters | `transport/http`, `store/postgres`, `store/redis` | `domain`, `limits`, and at most one use-case package |
| composition root | `cmd/api` | everything — the only place that names concrete types |

What holds that shape is where the interfaces live. Each service package declares the
store interface it needs — `project.Store`, `sandbox.Store`, `auth.UserLookup`,
`auth.StateStore` — so an interface is owned by its consumer, not its implementer, and
the adapter depends on the service rather than the reverse. The payoff is that each package can be
tested against a hand-written fake with no database behind it, and replacing Postgres
means satisfying those interfaces again rather than editing the services.

## Rate limiting is layered, and each layer answers a different question

Three buckets, applied in the order the request can afford them:

| layer | key | where | why there |
|---|---|---|---|
| IP | `rl:ip:<addr>` | `/auth/*` | no identity exists yet, so the address is the only key available |
| identity | `rl:user:<uuid>` | `/v1/*`, right after authentication | bounds a caller *before* any database work |
| project | `rl:proj:<uuid>` | after membership is proven | charges the tenant whose plan sets the limit |

Tokens are not refunded when a later layer rejects. A request that burns identity
tokens and then fails authorization has still consumed the work it caused.

## Token bucket, not a fixed window

Token bucket approach is chosen over a fixed-window counter. 
Although fixed-window is simpler, it behaves incorrectly on window boundary, 
a bucket also lets burst and sustained rate be set independently.

- `requests_per_minute` is the refill rate — the sustained throughput.
- `burst` is the bucket's capacity, which is *both* the value an absent key starts
  at and the hard ceiling refill can reach.

The implementation is one Lua script — atomic, refilling lazily from a stored timestamp.

## Custom token cost per operation

Not every request costs the same to serve, so routes are weighted rather than given
their own limiters:

| route | cost |
|---|---|
| create project, create sandbox | 5 |
| add member | 2 |
| everything else | 1 |

## Principal cache + singleflight

Every authenticated request has to map Hydra's `sub` to a local user row. Nothing
about that row changes, so a 30-second in-process cache removes one query per request.

`singleflight` matters on a cold start. 

## The plan lives on the project, not the user

A sandbox is billed to the tenant that holds it, and a project is the tenant.

## A denormalized counter makes the quota O(1)

`project_sandbox_counters` makes the quota check O(1).

Admission control is a single-row read inside the create transaction:

## Pagination

Every list endpoint instead orders by `(created_at, id)` and seeks past the last row
returned. The cursor is a base64url token carrying both values, opaque by intent so 
its shape can change without breaking clients.

## Scaling to millions of users and billions of sandboxes

At 10⁹ sandboxes the row data is a few hundred GB and its keyset index a few tens of
GB, while `users` at 10⁶ and `project_members` at ~10⁷ rows stay negligible. So
**`sandboxes` is the table whose size forces a structural change** — and it is also
the one table every query already filters by `project_id`, which makes that the
natural shard key. Everything else stays on a single global primary with read
replicas:

| Table | Where | Why |
|---|---|---|
| `sandboxes` | sharded by `hash(project_id)` | the only unbounded table; every access path carries `project_id`, so routing and partition pruning both work without touching a query |
| `project_sandbox_counters` | sharded by `hash(project_id)` | must land on the same shard as `sandboxes`, or the quota's `FOR UPDATE` and the insert can no longer share a transaction |
| `projects` | global | small, and the plan source every project-scoped request reads |
| `project_members` | global | the authorization check, and the one query with no `project_id` in hand |
| `users` | global | resolved by Hydra `sub`, with no project in scope |
| `plans` | global | a handful of near-static rows |

Redis needs nothing: buckets are already per-tenant single-key operations, so they
shard by key hash.

