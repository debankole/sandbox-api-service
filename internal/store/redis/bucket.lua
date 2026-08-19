-- Token bucket, one key per invocation.
--
-- KEYS[1] bucket key
-- ARGV[1] now in unix milliseconds (passed in, never read from Redis TIME, so
--         tests can advance the clock deterministically instead of sleeping)
-- ARGV[2] capacity in tokens
-- ARGV[3] refill rate in tokens per millisecond
-- ARGV[4] cost in tokens
--
-- Returns {allowed, remaining, retry_after_ms}
--
-- The whole read-compute-write must be one atomic step: as separate commands,
-- two concurrent requests both observe one remaining token and both allow.

local key      = KEYS[1]
local now      = tonumber(ARGV[1])
local capacity = tonumber(ARGV[2])
local rate     = tonumber(ARGV[3])
local cost     = tonumber(ARGV[4])

local stored = redis.call('HMGET', key, 'tokens', 'last_refill_ms')
local tokens = tonumber(stored[1])
local last   = tonumber(stored[2])

-- An absent key is a full bucket. That is also why an expired key is safe: the
-- TTL is set to the time the bucket needs to refill completely, so anything
-- that expires would have been full anyway.
if tokens == nil or last == nil then
  tokens = capacity
  last   = now
end

-- Lazy refill: credit the time elapsed since the last write. No timer, no
-- background job.
local elapsed = now - last
if elapsed > 0 then
  tokens = math.min(capacity, tokens + elapsed * rate)
end

if tokens < cost then
  -- Reject without writing. `last` stays where it was, so the next call
  -- recomputes from the same baseline over a longer elapsed window — the
  -- arithmetic stays correct without a write on the rejection path.
  local retry = math.ceil((cost - tokens) / rate)
  return {0, math.floor(tokens), retry}
end

tokens = tokens - cost
redis.call('HSET', key, 'tokens', tokens, 'last_refill_ms', now)

-- Expire once the bucket would have refilled to capacity, plus a minute of
-- slack. Idle tenants then cost no memory, which is what makes per-tenant keys
-- viable at millions of users.
local ttl = math.ceil((capacity - tokens) / rate) + 60000
redis.call('PEXPIRE', key, ttl)

return {1, math.floor(tokens), 0}
