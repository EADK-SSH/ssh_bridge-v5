# Skill: Agent 锁

SID 约定：`<主机名>-<后缀>`（例 `DESKTOP-4CNEDNT-7f3a`）。请求头建议带 `X-Agent-Host: <主机名>`；未带时服务端从 SID 最后一个 `-` 之前推断 `agent_host`。

```bash
curl -s -X POST -H 'Content-Type: application/json' \
  -H 'X-Agent-Session: DESKTOP-4CNEDNT-7f3a' -H 'X-Agent-Host: DESKTOP-4CNEDNT' \
  -d '{"board":"BOARD","ttl_ms":3600000}' http://HOST:18081/lock
curl -s -X POST -H 'Content-Type: application/json' \
  -H 'X-Agent-Session: DESKTOP-4CNEDNT-7f3a' \
  -d '{"board":"BOARD"}' http://HOST:18081/unlock
```

查锁：`GET /status?board=BOARD&view=agent` → `agent_lock.held` / `agent_host` / `session_id` / `expires_in_ms`。
