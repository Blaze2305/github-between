#!/usr/bin/env python3
"""
Load testing script for the GitHub proxy server.

Sends concurrent read-only GitHub API requests through the proxy
while polling and recording server stats.
"""

import argparse
import json
import os
import sys
import time
import threading
from concurrent.futures import ThreadPoolExecutor, as_completed
from dataclasses import dataclass, field
from datetime import datetime
from typing import Optional

try:
    import requests
except ImportError:
    print("Error: requests library not installed. Run: pip install requests")
    sys.exit(1)


# Read-only GitHub API endpoints to test
READ_ONLY_ENDPOINTS = [
    "/repos/blaze2305/partial-json-parser/commits",
    "/repositories",
    "/users/blaze2305/repos",
    "/repos/blaze2305/partial-json-parser/activity",
]


@dataclass
class RequestResult:
    endpoint: str
    status_code: int
    duration_ms: float
    success: bool
    error: Optional[str] = None


@dataclass
class StatsSnapshot:
    timestamp: str
    stats: dict


@dataclass
class LoadTestResults:
    start_time: str
    end_time: str
    total_requests: int
    successful_requests: int
    failed_requests: int
    total_duration_seconds: float
    requests_per_second: float
    avg_latency_ms: float
    min_latency_ms: float
    max_latency_ms: float
    p50_latency_ms: float
    p95_latency_ms: float
    p99_latency_ms: float
    status_codes: dict
    stats_snapshots: list = field(default_factory=list)


class StatsPoller:
    """Polls server stats endpoint in a background thread."""

    def __init__(self, server_url: str, interval_seconds: float = 1.0):
        self.server_url = server_url.rstrip("/")
        self.interval = interval_seconds
        self.snapshots: list[StatsSnapshot] = []
        self._stop_event = threading.Event()
        self._thread: Optional[threading.Thread] = None

    def start(self):
        """Start polling stats in background."""
        self._stop_event.clear()
        self._thread = threading.Thread(target=self._poll_loop, daemon=True)
        self._thread.start()

    def stop(self):
        """Stop polling and wait for thread to finish."""
        self._stop_event.set()
        if self._thread:
            self._thread.join(timeout=5.0)

    def _poll_loop(self):
        """Background polling loop."""
        while not self._stop_event.is_set():
            try:
                resp = requests.get(f"{self.server_url}/_stats", timeout=5.0)
                if resp.status_code == 200:
                    snapshot = StatsSnapshot(
                        timestamp=datetime.now().isoformat(),
                        stats=resp.json(),
                    )
                    self.snapshots.append(snapshot)
            except Exception as e:
                # Log error but continue polling
                snapshot = StatsSnapshot(
                    timestamp=datetime.now().isoformat(),
                    stats={"error": str(e)},
                )
                self.snapshots.append(snapshot)

            self._stop_event.wait(self.interval)

    def get_snapshots(self) -> list[dict]:
        """Return collected snapshots as dicts."""
        return [{"timestamp": s.timestamp, "stats": s.stats} for s in self.snapshots]


class LoadTester:
    """Executes load tests against the proxy server."""

    def __init__(
        self,
        server_url: str,
        num_requests: int,
        num_workers: int,
        endpoints: Optional[list[str]] = None,
    ):
        self.server_url = server_url.rstrip("/")
        self.num_requests = num_requests
        self.num_workers = num_workers
        self.endpoints = endpoints or READ_ONLY_ENDPOINTS
        self.results: list[RequestResult] = []

    def _make_request(self, request_id: int) -> RequestResult:
        """Make a single request to a random endpoint."""
        endpoint = self.endpoints[request_id % len(self.endpoints)]
        url = f"{self.server_url}{endpoint}"

        start_time = time.perf_counter()
        try:
            resp = requests.get(url, timeout=30.0)
            duration_ms = (time.perf_counter() - start_time) * 1000

            return RequestResult(
                endpoint=endpoint,
                status_code=resp.status_code,
                duration_ms=duration_ms,
                success=200 <= resp.status_code < 300,
            )
        except Exception as e:
            duration_ms = (time.perf_counter() - start_time) * 1000
            return RequestResult(
                endpoint=endpoint,
                status_code=0,
                duration_ms=duration_ms,
                success=False,
                error=str(e),
            )

    def run(self, stats_poller: Optional[StatsPoller] = None) -> LoadTestResults:
        """Execute the load test."""
        print(
            f"Starting load test: {self.num_requests} requests with {self.num_workers} workers"
        )
        print(f"Target server: {self.server_url}")
        print(f"Endpoints: {', '.join(self.endpoints)}")
        print("-" * 60)

        # Start stats poller if provided
        if stats_poller:
            stats_poller.start()

        start_time = datetime.now()
        start_perf = time.perf_counter()

        # Execute requests concurrently
        with ThreadPoolExecutor(max_workers=self.num_workers) as executor:
            futures = {
                executor.submit(self._make_request, i): i
                for i in range(self.num_requests)
            }

            completed = 0
            for future in as_completed(futures):
                result = future.result()
                self.results.append(result)
                completed += 1

                # Progress update every 10%
                if completed % max(1, self.num_requests // 10) == 0:
                    pct = (completed / self.num_requests) * 100
                    print(f"Progress: {completed}/{self.num_requests} ({pct:.0f}%)")

        end_perf = time.perf_counter()
        end_time = datetime.now()
        total_duration = end_perf - start_perf

        # Stop stats poller
        if stats_poller:
            stats_poller.stop()

        # Calculate results
        return self._calculate_results(
            start_time, end_time, total_duration, stats_poller
        )

    def _calculate_results(
        self,
        start_time: datetime,
        end_time: datetime,
        total_duration: float,
        stats_poller: Optional[StatsPoller],
    ) -> LoadTestResults:
        """Calculate statistics from results."""
        successful = [r for r in self.results if r.success]
        failed = [r for r in self.results if not r.success]

        latencies = sorted([r.duration_ms for r in self.results])

        def percentile(data: list[float], p: float) -> float:
            if not data:
                return 0.0
            k = (len(data) - 1) * p / 100
            f = int(k)
            c = f + 1 if f + 1 < len(data) else f
            return data[f] + (k - f) * (data[c] - data[f])

        # Count status codes
        status_codes: dict[int, int] = {}
        for r in self.results:
            status_codes[r.status_code] = status_codes.get(r.status_code, 0) + 1

        return LoadTestResults(
            start_time=start_time.isoformat(),
            end_time=end_time.isoformat(),
            total_requests=len(self.results),
            successful_requests=len(successful),
            failed_requests=len(failed),
            total_duration_seconds=total_duration,
            requests_per_second=len(self.results) / total_duration
            if total_duration > 0
            else 0,
            avg_latency_ms=sum(latencies) / len(latencies) if latencies else 0,
            min_latency_ms=min(latencies) if latencies else 0,
            max_latency_ms=max(latencies) if latencies else 0,
            p50_latency_ms=percentile(latencies, 50),
            p95_latency_ms=percentile(latencies, 95),
            p99_latency_ms=percentile(latencies, 99),
            status_codes=status_codes,
            stats_snapshots=stats_poller.get_snapshots() if stats_poller else [],
        )


def calculate_app_usage_stats(snapshots: list[dict]) -> dict[str, dict]:
    """Calculate average usage statistics per app from snapshots."""
    app_usage: dict[str, list[int]] = {}

    for snapshot in snapshots:
        stats = snapshot.get("stats", {})
        if "error" in stats:
            continue

        apps = stats.get("apps", [])
        for app in apps:
            name = app.get("name") or app.get("client_id", "unknown")
            rate_limit = app.get("rate_limit", {})
            used = rate_limit.get("used", 0)

            if name not in app_usage:
                app_usage[name] = []
            app_usage[name].append(used)

    # Calculate stats for each app
    result = {}
    for name, usages in app_usage.items():
        if usages:
            result[name] = {
                "avg_used": sum(usages) / len(usages),
                "min_used": min(usages),
                "max_used": max(usages),
                "samples": len(usages),
            }

    return result


def print_results(results: LoadTestResults):
    """Print results to console."""
    print("\n" + "=" * 60)
    print("LOAD TEST RESULTS")
    print("=" * 60)
    print(f"Duration:          {results.total_duration_seconds:.2f}s")
    print(f"Total Requests:    {results.total_requests}")
    print(f"Successful:        {results.successful_requests}")
    print(f"Failed:            {results.failed_requests}")
    print(f"Requests/sec:      {results.requests_per_second:.2f}")
    print("-" * 60)
    print("Latency (ms):")
    print(f"  Min:             {results.min_latency_ms:.2f}")
    print(f"  Avg:             {results.avg_latency_ms:.2f}")
    print(f"  Max:             {results.max_latency_ms:.2f}")
    print(f"  P50:             {results.p50_latency_ms:.2f}")
    print(f"  P95:             {results.p95_latency_ms:.2f}")
    print(f"  P99:             {results.p99_latency_ms:.2f}")
    print("-" * 60)
    print("Status Codes:")
    for code, count in sorted(results.status_codes.items()):
        print(f"  {code}: {count}")
    print("-" * 60)

    # Print per-app usage stats
    if results.stats_snapshots:
        app_stats = calculate_app_usage_stats(results.stats_snapshots)
        if app_stats:
            print("App Usage (rate_limit.used):")
            for name, stats in sorted(app_stats.items()):
                print(f"  {name}:")
                print(f"    Avg:  {stats['avg_used']:.1f}")
                print(f"    Min:  {stats['min_used']}")
                print(f"    Max:  {stats['max_used']}")
            print("-" * 60)

    print(f"Stats Snapshots:   {len(results.stats_snapshots)}")
    print("=" * 60)


def save_results(results: LoadTestResults, output_path: str):
    """Save results to JSON file."""
    # Calculate app usage stats
    app_usage_stats = {}
    if results.stats_snapshots:
        app_usage_stats = calculate_app_usage_stats(results.stats_snapshots)

    data = {
        "start_time": results.start_time,
        "end_time": results.end_time,
        "total_requests": results.total_requests,
        "successful_requests": results.successful_requests,
        "failed_requests": results.failed_requests,
        "total_duration_seconds": results.total_duration_seconds,
        "requests_per_second": results.requests_per_second,
        "latency_ms": {
            "avg": results.avg_latency_ms,
            "min": results.min_latency_ms,
            "max": results.max_latency_ms,
            "p50": results.p50_latency_ms,
            "p95": results.p95_latency_ms,
            "p99": results.p99_latency_ms,
        },
        "status_codes": {str(k): v for k, v in results.status_codes.items()},
        "app_usage": app_usage_stats,
        "stats_snapshots": results.stats_snapshots,
    }

    with open(output_path, "w") as f:
        json.dump(data, f, indent=2)

    print(f"\nResults saved to: {output_path}")


def main():
    parser = argparse.ArgumentParser(
        description="Load test the GitHub proxy server",
        formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog="""
Examples:
  %(prog)s http://localhost:8080 -n 100 -w 10
  %(prog)s http://localhost:8080 -n 1000 -w 50 -o results.json
  %(prog)s http://localhost:8080 -n 500 -w 20 --stats-interval 0.5
        """,
    )

    parser.add_argument(
        "server",
        help="Server address (e.g., http://localhost:8080)",
    )
    parser.add_argument(
        "-n",
        "--num-requests",
        type=int,
        default=100,
        help="Total number of requests to make (default: 100)",
    )
    parser.add_argument(
        "-w",
        "--workers",
        type=int,
        default=10,
        help="Number of concurrent workers (default: 10)",
    )
    parser.add_argument(
        "-o",
        "--output",
        type=str,
        default=None,
        help="Output file path for JSON results (default: loadtest_results_<timestamp>.json)",
    )
    parser.add_argument(
        "--stats-interval",
        type=float,
        default=1.0,
        help="Interval in seconds for polling stats (default: 1.0)",
    )
    parser.add_argument(
        "--no-stats",
        action="store_true",
        help="Disable stats polling",
    )
    parser.add_argument(
        "-e",
        "--endpoints",
        type=str,
        nargs="+",
        default=None,
        help=f"Custom endpoints to test (default: {READ_ONLY_ENDPOINTS})",
    )

    args = parser.parse_args()

    # Validate inputs
    if args.num_requests < 1:
        parser.error("Number of requests must be at least 1")
    if args.workers < 1:
        parser.error("Number of workers must be at least 1")
    if args.workers > args.num_requests:
        args.workers = args.num_requests
        print(f"Note: Reduced workers to {args.workers} (equal to request count)")

    # Setup stats poller
    stats_poller = None
    if not args.no_stats:
        stats_poller = StatsPoller(args.server, args.stats_interval)

    # Run load test
    tester = LoadTester(
        server_url=args.server,
        num_requests=args.num_requests,
        num_workers=args.workers,
        endpoints=args.endpoints,
    )

    results = tester.run(stats_poller)

    # Print results
    print_results(results)

    # Save results
    output_path = args.output
    if output_path is None:
        timestamp = datetime.now().strftime("%Y%m%d_%H%M%S")
        output_path = f"loadtest_results_{timestamp}.json"

    save_results(results, output_path)


if __name__ == "__main__":
    main()
