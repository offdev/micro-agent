# Configuration

**Package:** `internal/config`  
**Last updated:** 2026-03-12  
**Milestone:** 5 (JSON config & Docker)

---

## Overview

Configuration is loaded from a JSON file and environment variables. **Environment variables override file values.** The config file uses a nested schema. File path is `$UA_CONFIG` or `~/.micro-agent/config.json`. Missing or unreadable file is ignored (defaults are used).

---

## Nested schema

| Top-level key | Description |
|---------------|-------------|
| `default` | Provider, model, base_url, max_tokens, workdir, log_file, compaction, shell_exec, top_p, top_k, min_p, presence_penalty, repetition_penalty |
| `llamacpp` | host, port — used to build base URL when `default.base_url` is absent |
| `memory` | backend, path, embed — long-term memory DB path and whether to use embeddings (default true) |
| `channels` | telegram (token, chat_id), cron (enabled, interval, heartbeat_file) |
| `tools` | browserless_url |

**Base URL:** `default.base_url` wins if set. Otherwise `llamacpp.host` + `llamacpp.port` are used (default host `127.0.0.1`, port `8080`). The env var `LLAMA_URL` overrides any file value.

**Path expansion:** Paths in the file support `~` (home) and `$VAR`; they are expanded by `internal/config` before use.

---

## Example file

See `examples/config.json` for a full valid example. Minimal:

```json
{
  "default": {
    "base_url": "http://localhost:8080",
    "model": "default",
    "max_tokens": 8192,
    "workdir": "~/.micro-agent/workdir",
    "log_file": "~/.micro-agent/ua.log"
  },
  "llamacpp": { "host": "127.0.0.1", "port": 8080 },
  "memory": { "backend": "sqlite", "path": "~/.micro-agent/mem.db", "embed": true },
  "channels": {
    "telegram": { "token": "", "chat_id": 0 },
    "cron": { "enabled": false, "interval": "1m", "heartbeat_file": "HEARTBEAT.md" }
  },
  "tools": { "browserless_url": "" }
}
```

---

## Environment variables

Env always overrides the config file. Common variables:

| Variable | Description | Default (if unset in file) |
|----------|-------------|----------------------------|
| `UA_CONFIG` | Config file path | `~/.micro-agent/config.json` |
| `LLAMA_URL` | llama-server base URL | `http://localhost:8080` |
| `AGENT_MODEL` | Model name | `default` |
| `AGENT_MAX_TOKENS` | Max tokens per call | `8192` |
| `AGENT_MAX_MESSAGES` | Max messages per session (0 = unlimited) | `0` |
| `AGENT_TOP_P` | Nucleus sampling threshold (0 = provider default) | `0` |
| `AGENT_TOP_K` | Top-K sampling (0 = provider default) | `0` |
| `AGENT_MIN_P` | Minimum token probability (0 = provider default) | `0` |
| `AGENT_PRESENCE_PENALTY` | Presence penalty (0 = provider default) | `0` |
| `AGENT_REPETITION_PENALTY` | Repetition penalty (0 = provider default) | `0` |
| `WORKDIR` | Working directory | `~/.micro-agent/workdir` |
| `MEMORY_DB` | SQLite DB path used only by the cron channel for tick persistence | `~/.micro-agent/mem.db` |
| `MEMORY_EMBED` | Enable Milvus-backed semantic memory (requires backend `/v1/embeddings`) | `true` |
| `MILVUS_ADDR` | Milvus endpoint (host:port) for long-term memory | `localhost:19530` |
| `MILVUS_USERNAME` | Optional Milvus username | — |
| `MILVUS_PASSWORD` | Optional Milvus password | — |
| `MILVUS_DB` | Optional Milvus logical database name | — |
| `MILVUS_COLLECTION` | Milvus collection name for memories | `memories` |
| `LOG_FILE` | Log file path | `~/.micro-agent/ua.log` |
| `COMPACTION_STRATEGY` | `truncate` or `summarize` | `truncate` |
| `COMPACTION_THRESHOLD` | Token threshold for summarization | `0.75 * AGENT_MAX_TOKENS` |
| `SHELL_EXEC` | Enable shell_exec tool | `false` |
| `BROWSERLESS_URL` | Browserless Chromium base URL (e.g. `http://localhost:3000`) used by browser_content, browser_screenshot, and browser_search tools | — |
| `TELEGRAM_BOT_TOKEN` | Telegram bot token (enables Telegram channel) | — |
| `TELEGRAM_CHAT_ID` | Default chat ID for telegram_send | `0` |
| `CRON_ENABLED` | Enable cron/heartbeat channel | `false` |
| `HEARTBEAT_FILE` | Heartbeat content file path | `HEARTBEAT.md` |
| `CRON_INTERVAL` | Cron tick interval (e.g. `1m`) | `1m` |

---

## Resolved Config struct

`config.Load()` returns a single `Config` struct used by `internal/app` and `cmd/ua`. All paths are expanded; durations are parsed. No consumer code needs to know about the nested file shape. Milvus connection fields (`MilvusAddr`, `MilvusUsername`, `MilvusPassword`, `MilvusDBName`, `MilvusCollection`) are resolved from the `memory` section and corresponding env vars.

---

## Docker

The agent can run in Docker; llama-server is **not** in the same compose. It must be running elsewhere (e.g. on the host). From repo root:

```bash
docker compose -f deploy/docker-compose.yml up --build
```

Set `LLAMA_URL` so the agent reaches llama-server (e.g. `http://host.docker.internal:8080` when llama-server runs on the host). The compose file mounts volumes for workdir and (optional) cron tick DB; `WORKDIR` and `MEMORY_DB` are set in the service environment. **Milvus standalone** is included in the same compose (etcd, minio, standalone); the agent service has `MILVUS_ADDR=standalone:19530` and starts after Milvus is healthy. See `docker-compose.yml` and `deploy/Dockerfile`.
