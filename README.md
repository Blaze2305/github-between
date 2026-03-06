# GitHub Proxy
lorem ipsum
A load-balancing reverse proxy for the GitHub API that distributes requests across multiple GitHub App installations to maximize rate limit capacity.

- **Rate Limit Load Balancing**: Automatically routes requests to the GitHub App with the lowest API usage
- **Multiple Storage Backends**: In-memory (single instance) or Redis (distributed)
- **Connection Pooling**: Shared HTTP transport with keep-alive for optimal performance

## Quick Start

### Prerequisites

- Go 1.25+
- One or more GitHub App installations
- (Optional) Redis for distributed deployments

### Installation

```bash
git clone https://github.com/blaze2305/github_proxy.git
cd github_proxy
go build -o github-proxy .
```

### Configuration

Create a `config.json` file:

```json
{
  "listen_addr": ":8080",
  "github_api_base": "https://api.github.com",
  "store": {
    "type": "in-memeory"
  },
  "apps": [
    {
      "name": "my-app-1",
      "client_id": "Iv1.abc123",
      "installation_id": 12345678,
      "private_key": "BASE64_ENCODED_PRIVATE_KEY"
    },
    {
      "name": "my-app-2",
      "client_id": "Iv1.def456",
      "installation_id": 87654321,
      "private_key": "BASE64_ENCODED_PRIVATE_KEY"
    }
  ]
}
```

The `private_key` must be base64-encoded. Encode your PEM file:

```bash
base64 -i path/to/private-key.pem
```

### Running

```bash
./github-proxy -config config.json
```

### Using Docker

```bash
# Build and run with Redis
docker-compose up -d

# Or build manually
docker build -t github-proxy .
docker run -p 8080:8080 -v $(pwd)/config.json:/app/config.json:ro github-proxy
```

## Usage

Point your GitHub API requests to the proxy instead of `api.github.com`:

```bash
# Instead of:
curl https://api.github.com/repos/owner/repo

# Use:
curl http://localhost:8080/repos/owner/repo
```

The proxy automatically:
1. Selects the app with the lowest `rate_limit.used` value
2. Adds the appropriate authentication headers
3. Forwards the request to GitHub
4. Updates rate limit tracking from the response

## API Endpoints

| Endpoint | Description |
|----------|-------------|
| `/_health` | Health check (returns `OK`) |
| `/_refresh` | Refresh the API usage stats by fetching from github |
| `/_stats` | JSON stats for all registered apps |
| `/*` | Proxied to GitHub API |

### Stats Response

```json
{
  "apps": [
    {
      "name": "my-app-1",
      "client_id": "Iv1.abc123",
      "rate_limit": {
        "limit": 5000,
        "remaining": 4800,
        "used": 200,
        "reset_at": "2024-01-15T12:00:00Z"
      }
    }
  ]
}
```

## Configuration Reference

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `listen_addr` | string | `:8080` | Address to listen on |
| `github_api_base` | string | `https://api.github.com` | GitHub API base URL |
| `store.type` | string | `in-memeory` | Storage backend (`in-memeory` or `redis`) |
| `store.redis_addr` | string | - | Redis address (required if type is `redis`) |
| `store.redis_pass` | string | - | Redis password |
| `store.redis_db` | int | `0` | Redis database number |
| `store.redis_prefix` | string | `ghproxy` | Redis key prefix |
| `apps[].name` | string | - | Display name for the app |
| `apps[].client_id` | string | - | GitHub App client ID |
| `apps[].installation_id` | int | - | GitHub App installation ID |
| `apps[].private_key` | string | - | Base64-encoded private key |

## Load Testing

A Python load testing script is included:

```bash
cd scripts
pip install requests
python loadtest.py http://localhost:8080 -n 100 -w 10
```

Options:
- `-n, --num-requests`: Total requests to make (default: 100)
- `-w, --workers`: Concurrent workers (default: 10)
- `-o, --output`: Output file for results
- `--stats-interval`: Stats polling interval in seconds (default: 1.0)

Eg:

```bash
python loadtest.py  http://localhost:8080 -n 10000 -w 100
```

make 10000 request using 100 workers to the proxy and then shows + saves the results.


### Load test results - Without cache

I created 3 github apps ( `Pranav test app 1`,`Pranav test app 2` & `Pranav test app 3`) , and installed it for
blaze2305 (me) for all my 83 ( as of 6/2/2026 ) repositories.

#### Config

```json
{
  "listen_addr": ":8080",
  "github_api_base": "https://api.github.com",
  "store": {
    "type": "redis",
    "redis_addr": "redis:6379",
    "redis_pass": "",
    "redis_db": 0,
    "redis_prefix": "ghproxy"
  },
  "cache": {
    "enabled": false,
    "type": "redis",
    "ttl_seconds": 60,
    "redis_addr": "redis:6379",
    "redis_pass": "",
    "redis_db": 1
  },
  "apps": [
    {
      "name": "pranav-test-app-1",
      ...
    },
    {
      "name": "pranav-test-app-2",
      ...
    },
    {
      "name": "pranav-test-app-3",
      ...
    }
  ]
}
```

#### Initial stats

```json
{
  "apps": [
    {
      "name": "pranav-test-app-2",
      "client_id": "Iv23liBC3G2oJSTq85S0",
      "rate_limit": {
        "limit": 8150,
        "remaining": 8150,
        "used": 0,
        "reset_at": "2026-02-06T18:43:10Z"
      }
    },
    {
      "name": "pranav-test-app-3",
      "client_id": "Iv23liTtw0zreDKV12sD",
      "rate_limit": {
        "limit": 8150,
        "remaining": 8150,
        "used": 0,
        "reset_at": "2026-02-06T18:43:10Z"
      }
    },
    {
      "name": "pranav-test-app-1",
      "client_id": "Iv23liuiLuY95EhOqqEY",
      "rate_limit": {
        "limit": 8150,
        "remaining": 8150,
        "used": 0,
        "reset_at": "2026-02-06T18:43:09Z"
      }
    }
  ]
}
```

Ran the load test script to make 20000 ( which is more than double the max for one app ) requests using 100 workers.

```bash
docker compose down -v # to get rid of any lingering volumes from older runs
docker compose up # bring things up
python loadtest.py  http://localhost:8080 -n 20000 -w 100 # test!! LFG
```

#### Results

```bash
❯ python loadtest.py  http://localhost:8080 -n 20000 -w 100
Starting load test: 20000 requests with 100 workers
Target server: http://localhost:8080
Endpoints: /repos/blaze2305/partial-json-parser/commits, /repositories, /users/blaze2305/repos, /repos/blaze2305/partial-json-parser/activity
------------------------------------------------------------
Progress: 2000/20000 (10%)
Progress: 4000/20000 (20%)
Progress: 6000/20000 (30%)
Progress: 8000/20000 (40%)
Progress: 10000/20000 (50%)
Progress: 12000/20000 (60%)
Progress: 14000/20000 (70%)
Progress: 16000/20000 (80%)
Progress: 18000/20000 (90%)
Progress: 20000/20000 (100%)

============================================================
LOAD TEST RESULTS
============================================================
Duration:          87.95s
Total Requests:    20000
Successful:        20000
Failed:            0
Requests/sec:      227.40
------------------------------------------------------------
Latency (ms):
  Min:             308.77
  Avg:             435.55
  Max:             1898.07
  P50:             423.88
  P95:             573.14
  P99:             803.91
------------------------------------------------------------
Status Codes:
  200: 20000
------------------------------------------------------------
App Usage (rate_limit.used):
  pranav-test-app-1:
    Avg:  3301.1
    Min:  0
    Max:  6669
  pranav-test-app-2:
    Avg:  3299.1
    Min:  0
    Max:  6687
  pranav-test-app-3:
    Avg:  3301.7
    Min:  0
    Max:  6641
------------------------------------------------------------
Stats Snapshots:   88
============================================================
```

Each app used around 6600 requests ( ~80% of their total quota ) , with the sever handling 227 req/s 
The result json can be found in `scripts/loadtest_results_20000_req.json`

## Development

```bash
# Run tests
go test ./...

# Run tests with Redis (requires Redis running)
TEST_REDIS_ADDR=localhost:6379 go test ./store -v

# Build
go build -o github-proxy .
```


