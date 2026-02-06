# GitHub Proxy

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

## Development

```bash
# Run tests
go test ./...

# Run tests with Redis (requires Redis running)
TEST_REDIS_ADDR=localhost:6379 go test ./store -v

# Build
go build -o github-proxy .
``

