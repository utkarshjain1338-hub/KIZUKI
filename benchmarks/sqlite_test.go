package benchmarks

import (
	"context"
	"strings"
	"sync"
	"testing"
)

func TestSQLiteDrivers_ReliabilityAndConcurrency(t *testing.T) {
	ctx := context.Background()

	for _, drv := range Drivers {
		t.Run(drv.Name, func(t *testing.T) {
			dir := t.TempDir()
			writer, reader, err := OpenPair(drv.DriverName, dir+"/rel.db")
			if err != nil {
				t.Fatalf("OpenPair failed: %v", err)
			}

			// 1. Transaction rollback verification.
			tx, err := writer.BeginTx(ctx, nil)
			if err != nil {
				t.Fatalf("BeginTx: %v", err)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO study_sessions(id, status, started_at, last_activity_at) VALUES ('ses_rb', 'active', 1, 1)`); err != nil {
				t.Fatalf("insert in tx: %v", err)
			}
			if err := tx.Rollback(); err != nil {
				t.Fatalf("Rollback: %v", err)
			}
			var cnt int
			if err := reader.QueryRowContext(ctx, `SELECT count(*) FROM study_sessions WHERE id = 'ses_rb'`).Scan(&cnt); err != nil {
				t.Fatalf("query after rollback: %v", err)
			}
			if cnt != 0 {
				t.Fatalf("expected 0 rows after rollback, got %d", cnt)
			}

			// 2. Concurrent readers + serialized writer under -race.
			if _, err := writer.ExecContext(ctx, `INSERT INTO study_sessions(id, status, started_at, last_activity_at) VALUES ('ses_1', 'active', 1, 1)`); err != nil {
				t.Fatalf("seed session: %v", err)
			}
			if _, err := writer.ExecContext(ctx, `INSERT INTO sources(id, canonical_uri, domain, title, first_seen_at, last_seen_at) VALUES ('src_1', 'https://example.org', 'example.org', 'Example', 1, 1)`); err != nil {
				t.Fatalf("seed source: %v", err)
			}

			var wg sync.WaitGroup
			errCh := make(chan error, 12)

			// 4 concurrent readers
			for range 4 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for range 50 {
						var n int
						if err := reader.QueryRowContext(ctx, `SELECT count(*) FROM activity_events`).Scan(&n); err != nil {
							errCh <- err
							return
						}
					}
				}()
			}

			// 4 concurrent writers sharing serialized MaxOpenConns(1) writer pool
			for w := range 4 {
				wg.Add(1)
				go func(id int) {
					defer wg.Done()
					for i := range 25 {
						suffix := string(rune('a'+id)) + "_" + string(rune('0'+i))
						if err := insertEventAndJob(ctx, writer, suffix, int64(1000+id*100+i)); err != nil {
							errCh <- err
							return
						}
					}
				}(w)
			}
			wg.Wait()
			close(errCh)
			for err := range errCh {
				t.Fatalf("concurrent reader/writer error: %v", err)
			}

			// 3. Verify FTS5 sync and graceful DB closure.
			if _, err := writer.ExecContext(ctx, `INSERT INTO notes_fts(note_id, title, topic_name, body, tags) VALUES ('n1', 'GracefulClose', 'SQLite', 'GracefulClose test', 'db')`); err != nil {
				t.Fatalf("fts insert: %v", err)
			}
			var ftsCnt int
			if err := reader.QueryRowContext(ctx, `SELECT count(*) FROM notes_fts WHERE notes_fts MATCH 'GracefulClose'`).Scan(&ftsCnt); err != nil {
				t.Fatalf("fts match: %v", err)
			}
			if ftsCnt != 1 {
				t.Fatalf("expected 1 FTS match, got %d", ftsCnt)
			}

			if err := reader.Close(); err != nil {
				t.Fatalf("reader close: %v", err)
			}
			if err := writer.Close(); err != nil {
				t.Fatalf("writer close: %v", err)
			}
		})
	}
}

func TestBenchmarkA_And_B_SmallSmoke(t *testing.T) {
	ctx := context.Background()
	for _, drv := range Drivers {
		t.Run(strings.ReplaceAll(drv.Name, "/", "_"), func(t *testing.T) {
			dir := t.TempDir()
			seq, conc, err := RunBenchmarkA(ctx, drv.DriverName, dir)
			if err != nil {
				t.Fatalf("RunBenchmarkA failed: %v", err)
			}
			if seq.Count != 1000 || conc.Count != 1000 || conc.Errors != 0 {
				t.Fatalf("unexpected Benchmark A counts: seq=%+v conc=%+v", seq, conc)
			}

			cont, err := RunBenchmarkContention(ctx, drv.DriverName, t.TempDir())
			if err != nil {
				t.Fatalf("RunBenchmarkContention failed: %v", err)
			}
			if cont.Commits+cont.Stats.Errors != 1000 {
				t.Fatalf("expected 1000 total attempts, got commits=%d errs=%d", cont.Commits, cont.Stats.Errors)
			}
		})
	}
}
