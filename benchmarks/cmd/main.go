// Command benchrunner runs Benchmark A, B, and C for a single SQLite driver
// in an isolated process so RSS, CPU, and GC metrics are uncontaminated.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"runtime"
	"time"

	"github.com/utkarshjain1338-hub/KIZUKI/benchmarks"
)

func main() {
	driverName := flag.String("driver", "sqlite", "SQLite driver name: sqlite (modernc) or sqlite3 (mattn)")
	label := flag.String("label", "modernc.org/sqlite", "Human-readable driver label")
	flag.Parse()

	ctx := context.Background()
	dir, err := os.MkdirTemp("", "kizuki-bench-*")
	if err != nil {
		panic(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	before := benchmarks.CaptureResources()

	seq, conc, err := benchmarks.RunBenchmarkA(ctx, *driverName, dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Benchmark A failed: %v\n", err)
		os.Exit(1)
	}

	fts, err := benchmarks.RunBenchmarkB(ctx, *driverName, dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Benchmark B failed: %v\n", err)
		os.Exit(1)
	}

	cont, err := benchmarks.RunBenchmarkContention(ctx, *driverName, dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Benchmark Contention failed: %v\n", err)
		os.Exit(1)
	}

	runtime.GC()
	after := benchmarks.CaptureResources()

	fmt.Printf("=== Driver: %s (%s) ===\n", *label, *driverName)
	fmt.Printf("BenchA Sequential (1000 TX): total=%s throughput=%.1f tx/s p50=%s p95=%s p99=%s errs=%d busy=%d\n",
		seq.Total.Round(time.Millisecond), seq.Throughput, seq.P50, seq.P95, seq.P99, seq.Errors, seq.BusyErrors)
	fmt.Printf("BenchA Concurrent (10x100 TX, single writer pool): total=%s throughput=%.1f tx/s p50=%s p95=%s p99=%s errs=%d busy=%d\n",
		conc.Total.Round(time.Millisecond), conc.Throughput, conc.P50, conc.P95, conc.P99, conc.Errors, conc.BusyErrors)
	fmt.Printf("BenchContention (10x100 TX, 10 writer conns, busy_timeout=5000ms, max_retries=2): total=%s commits=%d throughput=%.1f tx/s p50=%s p95=%s p99=%s errs=%d busy=%d retries=%d\n",
		cont.Stats.Total.Round(time.Millisecond), cont.Commits, cont.Stats.Throughput, cont.Stats.P50, cont.Stats.P95, cont.Stats.P99, cont.Stats.Errors, cont.Stats.BusyErrors, cont.Retries)
	fmt.Printf("BenchB FTS5 (10000 notes ~3KB): populate=%s db_bytes=%d wal_bytes=%d\n",
		fts.PopulateDuration.Round(time.Millisecond), fts.DBBytes, fts.WALBytes)
	fmt.Printf("BenchB FTS5 Search (200 MATCH): total=%s throughput=%.1f q/s p50=%s p95=%s p99=%s\n",
		fts.SearchStats.Total.Round(time.Millisecond), fts.SearchStats.Throughput, fts.SearchStats.P50, fts.SearchStats.P95, fts.SearchStats.P99)
	fmt.Printf("BenchC Resources: rss_mb=%.2f user_cpu=%s sys_cpu=%s heap_alloc_mb=%.2f total_alloc_mb=%.2f num_gc=%d\n",
		float64(after.RSSBytes)/(1024*1024),
		after.UserCPUTime-before.UserCPUTime,
		after.SysCPUTime-before.SysCPUTime,
		float64(after.HeapAlloc)/(1024*1024),
		float64(after.TotalAlloc-before.TotalAlloc)/(1024*1024),
		after.NumGC-before.NumGC)
}
