package db

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
)

func TestRound35ImmediateTxLockPreventsConcurrentUpgradeBusy(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "txlock_test.db")
	conn, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer conn.Close()

	if _, err := conn.Exec(`CREATE TABLE IF NOT EXISTS txlock_counters (id INTEGER PRIMARY KEY, val INTEGER NOT NULL)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	if _, err := conn.Exec(`INSERT INTO txlock_counters (id, val) VALUES (1, 0)`); err != nil {
		t.Fatalf("seed row: %v", err)
	}

	const workers = 4
	const loops = 15
	errCh := make(chan error, workers*loops)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < loops; i++ {
				tx, err := conn.BeginTx(context.Background(), nil)
				if err != nil {
					errCh <- err
					return
				}
				var cur int
				if err := tx.QueryRow(`SELECT val FROM txlock_counters WHERE id = 1`).Scan(&cur); err != nil {
					_ = tx.Rollback()
					errCh <- err
					return
				}
				if _, err := tx.Exec(`UPDATE txlock_counters SET val = ? WHERE id = 1`, cur+1); err != nil {
					_ = tx.Rollback()
					errCh <- err
					return
				}
				if err := tx.Commit(); err != nil {
					errCh <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent read-then-write tx failed (expected _txlock=immediate to serialize): %v", err)
	}

	var got int
	if err := conn.QueryRow(`SELECT val FROM txlock_counters WHERE id = 1`).Scan(&got); err != nil {
		t.Fatalf("query final val: %v", err)
	}
	if got != workers*loops {
		t.Fatalf("expected final counter %d, got %d", workers*loops, got)
	}
}
