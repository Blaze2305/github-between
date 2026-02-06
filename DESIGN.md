# Design 

## Overview

The GitHub Proxy is a reverse proxy that load-balances GitHub API requests across multiple GitHub App installations. Its primary goal is to maximize available rate limit capacity by distributing requests to the app with the most remaining quota.

## Architecture

```
┌─────────────────────────────────────────────────────────────────┐
│                         GitHub Proxy                             │
│                                                                  │
│  ┌──────────┐    ┌──────────────┐    ┌────────────────────────┐ │
│  │  HTTP    │───▶│   Proxy      │───▶│      Selector          │ │
│  │  Server  │    │   Handler    │    │  (App Selection)       │ │
│  └──────────┘    └──────────────┘    └───────────┬────────────┘ │
│                         │                        │               │
│                         │                        ▼               │
│                         │            ┌────────────────────────┐ │
│                         │            │        Store           │ │
│                         │            │  (Memory or Redis)     │ │
│                         │            └────────────────────────┘ │
│                         ▼                                        │
│              ┌────────────────────┐                             │
│              │  GitHub API        │                             │
│              │  (via App Client)  │                             │
│              └────────────────────┘                             │
└─────────────────────────────────────────────────────────────────┘
```


### Proxy Server (`proxy/server.go`)

The HTTP server that handles all incoming requests.

**Endpoints:**
- `/_health` - Health check for load balancers/orchestrators
- `/_stats` - JSON endpoint returning rate limit stats for all apps
- `/*` - All other paths are proxied to GitHub API

**Request Flow:**
1. Receive incoming request
2. Call selector to get the least-used app
3. Create proxy request with same method, path, query, and headers
4. Strip `Authorization` and `Host` headers (oauth2 transport adds auth)
5. Forward request via the selected app's HTTP client
6. Parse rate limit headers from response
7. Update store with new rate limit info
8. Return response to client

## Rate Limit Headers

GitHub returns these headers on every response:

| Header | Description |
|--------|-------------|
| `X-RateLimit-Limit` | Maximum requests per hour (typically 5000 for apps) |
| `X-RateLimit-Remaining` | Requests remaining in current window |
| `X-RateLimit-Used` | Requests used in current window |
| `X-RateLimit-Reset` | Unix timestamp when the window resets |

The proxy parses these via `store.ParseRateLimitHeaders()` and updates the store after each proxied request.

## Scalability Considerations

### Single Instance (Memory Store)

- Suitable for moderate traffic
- All state in-memory, lost on restart
- Min-heap provides O(1) selection

### Multi-Instance (Redis Store)

- Horizontal scaling with shared state
- Rate limit data persists across restarts
- Redis sorted sets handle concurrent access
- Consider Redis cluster for high availability
