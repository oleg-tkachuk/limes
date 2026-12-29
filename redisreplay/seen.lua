-- Records one DPoP proof id in its holder's sorted set and reports what it
-- found: 0 for a new id, 1 for a replay, 2 for an id refused because the
-- holder's share is full.
--
-- KEYS[1]  the holder's sorted set
-- ARGV[1]  the member: the key's thumbprint and the proof's id
-- ARGV[2]  now, in Unix milliseconds of the caller's clock
-- ARGV[3]  when the id lapses, in Unix milliseconds of the caller's clock
-- ARGV[4]  how many live ids the holder may have
-- ARGV[5]  the call's own member, which no other call sends
--
-- Scores are expiries on the caller's clock, so what is live is decided here
-- and never by the server's clock; the key's TTL, a duration, only collects a
-- holder that has gone quiet.
--
-- A client that loses the script's reply sends the call again, and would
-- find the id its first run recorded. So the call's member is kept beside
-- the id, for as long: an id found with it is this call's own, and new. Its
-- score is the expiry negated, which keeps it out of the count of live ids,
-- and which the script before this one, still run by a replica not yet
-- upgraded, clears away as lapsed.
--
-- Redis over its maxmemory refuses a script's command that may grow it only
-- while the script has written nothing. So ZADD comes before any other write,
-- a removal among them, and what has lapsed is told by its score until then.
local key = KEYS[1]
local member = ARGV[1]
local now = tonumber(ARGV[2])
local expires = tonumber(ARGV[3])
local share = tonumber(ARGV[4])
local call = ARGV[5]

local found = redis.call('ZSCORE', key, member)
if found and tonumber(found) > now then
	if redis.call('ZSCORE', key, call) then
		return 0
	end
	return 1
end
if redis.call('ZCOUNT', key, '(' .. ARGV[2], '+inf') >= share then
	return 2
end
local ttl = expires - now
if ttl <= 0 then
	-- Lapsed already: nothing could replay it, so nothing is kept.
	return 0
end
-- ARGV[3] as sent: a Lua number may print in exponent form.
redis.call('ZADD', key, ARGV[3], member, '-' .. ARGV[3], call)
redis.call('ZREMRANGEBYSCORE', key, string.format('%.0f', -now), now)
if redis.call('PTTL', key) < ttl then
	redis.call('PEXPIRE', key, ttl)
end
return 0
