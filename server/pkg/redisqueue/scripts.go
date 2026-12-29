package redisqueue

import "github.com/redis/go-redis/v9"

// 每个主题固定使用同一 Redis 哈希槽。正文和凭据不拼入脚本。
// 时间与到期判断都由服务端执行，不依赖各消费进程的系统时间。
const clock = `
local ready,body,leases,failures,digests,sent,dead=unpack(KEYS)
local ts=redis.call("TIME")
local now=tonumber(ts[1])*1000+math.floor(tonumber(ts[2])/1000)
`

// 成功后只保留摘要，每次发布限量回收已过期的去重标记，不扫描整个主题。
var publish = redis.NewScript(clock + `
local id=ARGV[1]
local function forget(key)
  redis.call("ZREM",sent,key)
  redis.call("HDEL",digests,key)
end
for _,key in ipairs(redis.call("ZRANGEBYSCORE",sent,"-inf",now,"LIMIT",0,64)) do forget(key) end
local untilAt=redis.call("ZSCORE",sent,id)
if untilAt and tonumber(untilAt)<=now then forget(id) end
local known=redis.call("HGET",digests,id)
if known then
  if known==ARGV[3] then return 1 end
  return -1
end
if redis.call("HLEN",body)>=tonumber(ARGV[4]) then return -2 end
redis.call("HSET",body,id,ARGV[2])
redis.call("HSET",digests,id,ARGV[3])
redis.call("ZADD",ready,now,id)
return 1
`)

// 被领取的消息推迟到租约截止时再次可见，进程退出后不依赖额外的清理服务。
var receive = redis.NewScript(clock + `
local id=redis.call("ZRANGEBYSCORE",ready,"-inf",now,"LIMIT",0,1)[1]
if not id then return {} end
local payload=redis.call("HGET",body,id)
local count=tonumber(redis.call("HGET",failures,id) or "0")
if not payload or not count then return redis.error_reply("invalid queue state") end
redis.call("HSET",leases,id,ARGV[1])
redis.call("ZADD",ready,now+tonumber(ARGV[2]),id)
return {id,payload,count}
`)

var settle = redis.NewScript(clock + `
local id=ARGV[1]
local deadline=redis.call("ZSCORE",ready,id)
if not deadline or tonumber(deadline)<=now or redis.call("HGET",leases,id)~=ARGV[2] then return 0 end
redis.call("HDEL",leases,id)
if ARGV[3]=="sent" then
  redis.call("ZREM",ready,id)
  redis.call("HDEL",body,id)
  redis.call("HDEL",failures,id)
  redis.call("ZADD",sent,now+tonumber(ARGV[4]),id)
elseif ARGV[3]=="retry" then
  local n=redis.call("HINCRBY",failures,id,1)
  if n>=tonumber(ARGV[5]) then
    redis.call("ZREM",ready,id)
    redis.call("ZADD",dead,now,id)
  else
    redis.call("ZADD",ready,now+tonumber(ARGV[6]),id)
  end
else
  redis.call("ZADD",ready,now,id)
end
return 1
`)

var redrive = redis.NewScript(clock + `
local id=ARGV[1]
if redis.call("ZREM",dead,id)~=1 then return 0 end
redis.call("HDEL",failures,id)
redis.call("ZADD",ready,now,id)
return 1
`)

var dead = redis.NewScript(`return redis.call("ZRANGE",KEYS[7],0,ARGV[1])`)
