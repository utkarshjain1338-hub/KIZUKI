// Package benchmarks provides fair, isolated SQLite driver benchmarks comparing
// modernc.org/sqlite and github.com/mattn/go-sqlite3 under KIZUKI's target workloads.
package benchmarks

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	_ "github.com/mattn/go-sqlite3"
	_ "modernc.org/sqlite"
)

// DriverSpec identifies one SQLite driver under test.
type DriverSpec struct {
	Name       string
	DriverName string
}

// Drivers lists the two candidate SQLite drivers for Milestone 0.
var Drivers = []DriverSpec{
	{Name: "modernc.org/sqlite", DriverName: "sqlite"},
	{Name: "github.com/mattn/go-sqlite3", DriverName: "sqlite3"},
}

const schemaSQL = `
CREATE TABLE IF NOT EXISTS study_sessions (
    id TEXT PRIMARY KEY,
    status TEXT NOT NULL,
    started_at INTEGER NOT NULL,
    last_activity_at INTEGER NOT NULL,
    active_duration_sec INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS sources (
    id TEXT PRIMARY KEY,
    canonical_uri TEXT NOT NULL UNIQUE,
    domain TEXT NOT NULL,
    title TEXT NOT NULL,
    first_seen_at INTEGER NOT NULL,
    last_seen_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS activity_events (
    id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES study_sessions(id) ON DELETE CASCADE,
    source_id TEXT NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
    event_type TEXT NOT NULL,
    occurred_at INTEGER NOT NULL,
    duration_sec INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS ai_jobs (
    id TEXT PRIMARY KEY,
    job_type TEXT NOT NULL,
    idempotency_key TEXT NOT NULL UNIQUE,
    payload_json TEXT NOT NULL,
    status TEXT NOT NULL,
    priority INTEGER NOT NULL DEFAULT 100,
    run_after INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS notes (
    id TEXT PRIMARY KEY,
    slug TEXT NOT NULL UNIQUE,
    title TEXT NOT NULL,
    status TEXT NOT NULL,
    fts_rowid INTEGER NULL UNIQUE,
    updated_at INTEGER NOT NULL
);
CREATE VIRTUAL TABLE IF NOT EXISTS notes_fts USING fts5(
    note_id UNINDEXED,
    title,
    topic_name,
    body,
    tags,
    tokenize='porter unicode61'
);
`

// OpenPair opens separate writer (MaxOpenConns=1) and reader (MaxOpenConns=4) pools
// with identical KIZUKI pragmas.
func OpenPair(driverName, dbPath string) (writer *sql.DB, reader *sql.DB, err error) {
	writer, err = sql.Open(driverName, dbPath)
	if err != nil {
		return nil, nil, fmt.Errorf("open writer: %w", err)
	}
	writer.SetMaxOpenConns(1)
	writer.SetMaxIdleConns(1)

	if err := applyPragmas(writer, false); err != nil {
		_ = writer.Close()
		return nil, nil, fmt.Errorf("writer pragmas: %w", err)
	}
	if _, err := writer.Exec(schemaSQL); err != nil {
		_ = writer.Close()
		return nil, nil, fmt.Errorf("init schema: %w", err)
	}

	reader, err = sql.Open(driverName, dbPath)
	if err != nil {
		_ = writer.Close()
		return nil, nil, fmt.Errorf("open reader: %w", err)
	}
	reader.SetMaxOpenConns(4)
	reader.SetMaxIdleConns(4)
	if err := applyPragmas(reader, true); err != nil {
		_ = reader.Close()
		_ = writer.Close()
		return nil, nil, fmt.Errorf("reader pragmas: %w", err)
	}
	return writer, reader, nil
}

func applyPragmas(db *sql.DB, readOnly bool) error {
	pragmas := []string{
		"PRAGMA journal_mode = WAL;",
		"PRAGMA synchronous = NORMAL;",
		"PRAGMA foreign_keys = ON;",
		"PRAGMA busy_timeout = 5000;",
		"PRAGMA temp_store = MEMORY;",
		"PRAGMA secure_delete = ON;",
	}
	if readOnly {
		pragmas = append(pragmas, "PRAGMA query_only = ON;")
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
	}
	return nil
}

// LatencyStats summarizes percentile latencies in milliseconds.
type LatencyStats struct {
	Count      int
	Total      time.Duration
	Throughput float64 // ops/sec
	P50        time.Duration
	P95        time.Duration
	P99        time.Duration
	Errors     int64
	BusyErrors int64
}

func computeStats(samples []time.Duration, total time.Duration, errs, busyErrs int64) LatencyStats {
	cp := make([]time.Duration, len(samples))
	copy(cp, samples)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })

	pct := func(p float64) time.Duration {
		if len(cp) == 0 {
			return 0
		}
		idx := int(float64(len(cp)-1) * p)
		return cp[idx]
	}

	tp := 0.0
	if total > 0 {
		tp = float64(len(cp)) / total.Seconds()
	}

	return LatencyStats{
		Count:      len(cp),
		Total:      total,
		Throughput: tp,
		P50:        pct(0.50),
		P95:        pct(0.95),
		P99:        pct(0.99),
		Errors:     errs,
		BusyErrors: busyErrs,
	}
}

// ResourceSnapshot captures process RSS, CPU user+sys time, and Go heap metrics.
type ResourceSnapshot struct {
	RSSBytes    uint64
	UserCPUTime time.Duration
	SysCPUTime  time.Duration
	HeapAlloc   uint64
	TotalAlloc  uint64
	NumGC       uint32
}

// CaptureResources reads Linux /proc/self/status VmRSS, syscall.Getrusage, and runtime.MemStats.
func CaptureResources() ResourceSnapshot {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)

	rss := readVmRSS()
	return ResourceSnapshot{
		RSSBytes:    rss,
		UserCPUTime: time.Duration(ru.Utime.Sec)*time.Second + time.Duration(ru.Utime.Usec)*time.Microsecond,
		SysCPUTime:  time.Duration(ru.Stime.Sec)*time.Second + time.Duration(ru.Stime.Usec)*time.Microsecond,
		HeapAlloc:   ms.HeapAlloc,
		TotalAlloc:  ms.TotalAlloc,
		NumGC:       ms.NumGC,
	}
}

func readVmRSS() uint64 {
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				kb, _ := strconv.ParseUint(fields[1], 10, 64)
				return kb * 1024
			}
		}
	}
	return 0
}

// RunBenchmarkA executes 1,000 sequential TXs + 10-goroutine concurrent TXs (serialized pool).
func RunBenchmarkA(ctx context.Context, driverName, dir string) (seq LatencyStats, conc LatencyStats, err error) {
	dbPath := filepath.Join(dir, "bench_a.db")
	writer, reader, err := OpenPair(driverName, dbPath)
	if err != nil {
		return seq, conc, err
	}
	defer func() {
		_ = reader.Close()
		_ = writer.Close()
	}()

	now := time.Now().UTC().UnixMilli()
	if _, err := writer.ExecContext(ctx,
		`INSERT INTO study_sessions(id, status, started_at, last_activity_at, active_duration_sec) VALUES ('ses_1', 'active', ?, ?, 0)`,
		now, now); err != nil {
		return seq, conc, err
	}
	if _, err := writer.ExecContext(ctx,
		`INSERT INTO sources(id, canonical_uri, domain, title, first_seen_at, last_seen_at) VALUES ('src_1', 'https://go.dev/doc', 'go.dev', 'Go Docs', ?, ?)`,
		now, now); err != nil {
		return seq, conc, err
	}

	const seqN = 1000
	seqSamples := make([]time.Duration, 0, seqN)
	startSeq := time.Now()
	for i := range seqN {
		t0 := time.Now()
		if err := insertEventAndJob(ctx, writer, fmt.Sprintf("seq_%d", i), now+int64(i)); err != nil {
			return seq, conc, fmt.Errorf("seq tx %d: %w", i, err)
		}
		seqSamples = append(seqSamples, time.Since(t0))
	}
	seq = computeStats(seqSamples, time.Since(startSeq), 0, 0)

	const workers = 10
	const perWorker = 100
	var (
		mu       sync.Mutex
		samples  = make([]time.Duration, 0, workers*perWorker)
		errs     atomic.Int64
		busyErrs atomic.Int64
		wg       sync.WaitGroup
	)
	startConc := time.Now()
	for w := range workers {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for i := range perWorker {
				t0 := time.Now()
				err := insertEventAndJob(ctx, writer, fmt.Sprintf("conc_%d_%d", workerID, i), now+int64(workerID*1000+i))
				d := time.Since(t0)
				if err != nil {
					errs.Add(1)
					if strings.Contains(strings.ToLower(err.Error()), "busy") || strings.Contains(strings.ToLower(err.Error()), "locked") {
						busyErrs.Add(1)
					}
					continue
				}
				mu.Lock()
				samples = append(samples, d)
				mu.Unlock()
			}
		}(w)
	}
	wg.Wait()
	conc = computeStats(samples, time.Since(startConc), errs.Load(), busyErrs.Load())
	return seq, conc, nil
}

func insertEventAndJob(ctx context.Context, db *sql.DB, suffix string, ts int64) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO activity_events(id, session_id, source_id, event_type, occurred_at, duration_sec) VALUES (?, 'ses_1', 'src_1', 'heartbeat', ?, 15)`,
		"evt_"+suffix, ts); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO ai_jobs(id, job_type, idempotency_key, payload_json, status, priority, run_after, created_at, updated_at) VALUES (?, 'extract_content', ?, '{"source_id":"src_1"}', 'pending', 100, ?, ?, ?)`,
		"job_"+suffix, "key_"+suffix, ts, ts, ts); err != nil {
		return err
	}
	return tx.Commit()
}

// FTSResult holds Benchmark B metrics.
type FTSResult struct {
	PopulateDuration time.Duration
	SearchStats      LatencyStats
	DBBytes          int64
	WALBytes         int64
}

// RunBenchmarkB populates 10,000 ~3 KB notes in FTS5 and runs representative MATCH queries.
func RunBenchmarkB(ctx context.Context, driverName, dir string) (FTSResult, error) {
	var res FTSResult
	dbPath := filepath.Join(dir, "bench_b.db")
	writer, reader, err := OpenPair(driverName, dbPath)
	if err != nil {
		return res, err
	}
	defer func() {
		_ = reader.Close()
		_ = writer.Close()
	}()

	const totalNotes = 10000
	corpus := generateSyntheticNotes(totalNotes)

	startPop := time.Now()
	const batchSize = 500
	for start := 0; start < totalNotes; start += batchSize {
		end := start + batchSize
		if end > totalNotes {
			end = totalNotes
		}
		tx, err := writer.BeginTx(ctx, nil)
		if err != nil {
			return res, err
		}
		for i := start; i < end; i++ {
			n := corpus[i]
			r, err := tx.ExecContext(ctx,
				`INSERT INTO notes_fts(note_id, title, topic_name, body, tags) VALUES (?, ?, ?, ?, ?)`,
				n.id, n.title, n.topic, n.body, n.tags)
			if err != nil {
				_ = tx.Rollback()
				return res, fmt.Errorf("insert fts %d: %w", i, err)
			}
			rowid, err := r.LastInsertId()
			if err != nil {
				_ = tx.Rollback()
				return res, err
			}
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO notes(id, slug, title, status, fts_rowid, updated_at) VALUES (?, ?, ?, 'draft', ?, ?)`,
				n.id, n.slug, n.title, rowid, int64(1700000000000+i)); err != nil {
				_ = tx.Rollback()
				return res, fmt.Errorf("insert note %d: %w", i, err)
			}
		}
		if err := tx.Commit(); err != nil {
			return res, err
		}
	}
	res.PopulateDuration = time.Since(startPop)

	// Verify update & delete synchronization on one note.
	if err := verifyFTSSync(ctx, writer, reader); err != nil {
		return res, fmt.Errorf("fts sync check: %w", err)
	}

	queries := []string{
		"network security",
		"tls handshake",
		"sqlite wal concurrency",
		"distributed consensus raft",
		"memory safety ownership",
		"kernel page cache",
		"bayesian posterior update",
		"spaced repetition interval",
	}

	const searchRuns = 200
	samples := make([]time.Duration, 0, searchRuns)
	startSearch := time.Now()
	for i := range searchRuns {
		q := queries[i%len(queries)]
		t0 := time.Now()
		rows, err := reader.QueryContext(ctx,
			`SELECT note_id, title, bm25(notes_fts) AS rank FROM notes_fts WHERE notes_fts MATCH ? ORDER BY rank LIMIT 20`, q)
		if err != nil {
			return res, fmt.Errorf("search %q: %w", q, err)
		}
		for rows.Next() {
			var id, title string
			var rank float64
			if err := rows.Scan(&id, &title, &rank); err != nil {
				_ = rows.Close()
				return res, err
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return res, err
		}
		_ = rows.Close()
		samples = append(samples, time.Since(t0))
	}
	res.SearchStats = computeStats(samples, time.Since(startSearch), 0, 0)

	if st, err := os.Stat(dbPath); err == nil {
		res.DBBytes = st.Size()
	}
	if st, err := os.Stat(dbPath + "-wal"); err == nil {
		res.WALBytes = st.Size()
	}
	return res, nil
}

func verifyFTSSync(ctx context.Context, writer, reader *sql.DB) error {
	// Update note_0 via fts_rowid
	var ftsRowID int64
	if err := reader.QueryRowContext(ctx, `SELECT fts_rowid FROM notes WHERE id = 'note_0'`).Scan(&ftsRowID); err != nil {
		return err
	}
	tx, err := writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM notes_fts WHERE rowid = ?`, ftsRowID); err != nil {
		_ = tx.Rollback()
		return err
	}
	r, err := tx.ExecContext(ctx, `INSERT INTO notes_fts(note_id, title, topic_name, body, tags) VALUES ('note_0', 'UniqueZirconiumSyncTest', 'Testing', 'UniqueZirconiumSyncTest body', 'test')`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	newRowID, _ := r.LastInsertId()
	if _, err := tx.ExecContext(ctx, `UPDATE notes SET fts_rowid = ?, title = 'UniqueZirconiumSyncTest' WHERE id = 'note_0'`, newRowID); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	var cnt int
	if err := reader.QueryRowContext(ctx, `SELECT count(*) FROM notes_fts WHERE notes_fts MATCH 'UniqueZirconiumSyncTest'`).Scan(&cnt); err != nil {
		return err
	}
	if cnt != 1 {
		return fmt.Errorf("expected 1 FTS match after update, got %d", cnt)
	}

	// Delete note_0 and verify FTS row is removed.
	tx2, err := writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx2.ExecContext(ctx, `DELETE FROM notes_fts WHERE rowid = ?`, newRowID); err != nil {
		_ = tx2.Rollback()
		return err
	}
	if _, err := tx2.ExecContext(ctx, `DELETE FROM notes WHERE id = 'note_0'`); err != nil {
		_ = tx2.Rollback()
		return err
	}
	if err := tx2.Commit(); err != nil {
		return err
	}

	if err := reader.QueryRowContext(ctx, `SELECT count(*) FROM notes_fts WHERE notes_fts MATCH 'UniqueZirconiumSyncTest'`).Scan(&cnt); err != nil {
		return err
	}
	if cnt != 0 {
		return fmt.Errorf("expected 0 FTS matches after delete, got %d", cnt)
	}
	return nil
}

// ContentionResult summarizes the multi-connection SQLite writer contention benchmark.
type ContentionResult struct {
	Stats   LatencyStats
	Commits int64
	Retries int64
}

// RunBenchmarkContention opens 10 independent SQLite writer connections (one per goroutine)
// against the same WAL database with busy_timeout=5000ms and a bounded retry policy (max 2 retries, 5ms backoff).
func RunBenchmarkContention(ctx context.Context, driverName, dir string) (ContentionResult, error) {
	var res ContentionResult
	dbPath := filepath.Join(dir, "bench_contention.db")

	initDB, err := sql.Open(driverName, dbPath)
	if err != nil {
		return res, fmt.Errorf("open init db: %w", err)
	}
	initDB.SetMaxOpenConns(1)
	if err := applyPragmas(initDB, false); err != nil {
		_ = initDB.Close()
		return res, fmt.Errorf("init pragmas: %w", err)
	}
	if _, err := initDB.Exec(schemaSQL); err != nil {
		_ = initDB.Close()
		return res, fmt.Errorf("init schema: %w", err)
	}
	now := time.Now().UTC().UnixMilli()
	if _, err := initDB.ExecContext(ctx,
		`INSERT INTO study_sessions(id, status, started_at, last_activity_at, active_duration_sec) VALUES ('ses_1', 'active', ?, ?, 0)`,
		now, now); err != nil {
		_ = initDB.Close()
		return res, err
	}
	if _, err := initDB.ExecContext(ctx,
		`INSERT INTO sources(id, canonical_uri, domain, title, first_seen_at, last_seen_at) VALUES ('src_1', 'https://go.dev/doc', 'go.dev', 'Go Docs', ?, ?)`,
		now, now); err != nil {
		_ = initDB.Close()
		return res, err
	}
	_ = initDB.Close()

	const workers = 10
	const perWorker = 100
	const maxRetries = 2
	const retryBackoff = 5 * time.Millisecond

	conns := make([]*sql.DB, workers)
	for w := range workers {
		db, err := sql.Open(driverName, dbPath)
		if err != nil {
			for j := 0; j < w; j++ {
				_ = conns[j].Close()
			}
			return res, fmt.Errorf("open writer %d: %w", w, err)
		}
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
		if err := applyPragmas(db, false); err != nil {
			_ = db.Close()
			for j := 0; j < w; j++ {
				_ = conns[j].Close()
			}
			return res, fmt.Errorf("writer %d pragmas: %w", w, err)
		}
		conns[w] = db
	}
	defer func() {
		for _, db := range conns {
			_ = db.Close()
		}
	}()

	var (
		mu       sync.Mutex
		samples  = make([]time.Duration, 0, workers*perWorker)
		commits  atomic.Int64
		errs     atomic.Int64
		busyErrs atomic.Int64
		retries  atomic.Int64
		wg       sync.WaitGroup
	)

	start := time.Now()
	for w := range workers {
		wg.Add(1)
		go func(workerID int, db *sql.DB) {
			defer wg.Done()
			for i := range perWorker {
				t0 := time.Now()
				var lastErr error
				committed := false
				for attempt := 0; attempt <= maxRetries; attempt++ {
					suffix := fmt.Sprintf("mc_%d_%d", workerID, i)
					err := insertEventAndJob(ctx, db, suffix, now+int64(workerID*1000+i))
					if err == nil {
						committed = true
						break
					}
					lastErr = err
					if isBusyErr(err) {
						busyErrs.Add(1)
						if attempt < maxRetries {
							retries.Add(1)
							time.Sleep(retryBackoff)
							continue
						}
					}
					break
				}
				d := time.Since(t0)
				if !committed {
					errs.Add(1)
					_ = lastErr
					continue
				}
				commits.Add(1)
				mu.Lock()
				samples = append(samples, d)
				mu.Unlock()
			}
		}(w, conns[w])
	}
	wg.Wait()

	res.Commits = commits.Load()
	res.Retries = retries.Load()
	res.Stats = computeStats(samples, time.Since(start), errs.Load(), busyErrs.Load())
	return res, nil
}

func isBusyErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "busy") || strings.Contains(msg, "locked")
}

type syntheticNote struct {
	id, slug, title, topic, body, tags string
}

func generateSyntheticNotes(n int) []syntheticNote {
	rng := rand.New(rand.NewSource(42)) // Deterministic corpus
	topics := []string{
		"Network Security", "TLS Handshake", "SQLite WAL Concurrency",
		"Distributed Consensus", "Memory Safety", "Linux Kernel Page Cache",
		"Bayesian Inference", "Spaced Repetition",
	}
	vocab := []string{
		"network", "security", "tls", "handshake", "certificate", "sqlite", "wal",
		"concurrency", "transaction", "distributed", "consensus", "raft", "leader",
		"memory", "safety", "ownership", "kernel", "page", "cache", "bayesian",
		"posterior", "prior", "spaced", "repetition", "interval", "protocol",
		"encryption", "latency", "throughput", "index", "btree", "checkpoint",
	}

	basePara := strings.Repeat("KIZUKI structured study note paragraph covering technical concepts, invariants, and definitions. ", 30)
	notes := make([]syntheticNote, n)
	for i := range n {
		top := topics[i%len(topics)]
		var sb strings.Builder
		sb.Grow(3100)
		sb.WriteString("# ")
		sb.WriteString(top)
		sb.WriteString("\n\n")
		for range 12 {
			sb.WriteString(vocab[rng.Intn(len(vocab))])
			sb.WriteByte(' ')
		}
		sb.WriteString("\n\n")
		sb.WriteString(basePara)
		notes[i] = syntheticNote{
			id:    fmt.Sprintf("note_%d", i),
			slug:  fmt.Sprintf("note-%d", i),
			title: fmt.Sprintf("%s Study Note %d", top, i),
			topic: top,
			body:  sb.String(),
			tags:  "study,architecture,systems",
		}
	}
	return notes
}
