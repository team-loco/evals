package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

type ledger struct {
	db  *sql.DB
	run string
}

const schema = `
CREATE TABLE IF NOT EXISTS runs(
 id TEXT PRIMARY KEY, created INTEGER NOT NULL, state TEXT NOT NULL, snapshots BLOB NOT NULL,
 budget INTEGER NOT NULL, spent INTEGER NOT NULL DEFAULT 0,
 report BLOB, checksum TEXT);
CREATE TABLE IF NOT EXISTS work(
 run TEXT REFERENCES runs(id), task TEXT, subject TEXT, provider TEXT, role TEXT,
 state TEXT, PRIMARY KEY(run,task,subject));
CREATE TABLE IF NOT EXISTS attempts(
 token TEXT PRIMARY KEY, run TEXT REFERENCES runs(id), task TEXT, subject TEXT,
 expires INTEGER, state TEXT, usage BLOB);
CREATE UNIQUE INDEX IF NOT EXISTS active_task ON attempts(task) WHERE state='leased';
CREATE TABLE IF NOT EXISTS evidence(
 task TEXT PRIMARY KEY, token TEXT REFERENCES attempts(token), created INTEGER, data BLOB, checksum TEXT);
CREATE TABLE IF NOT EXISTS events(
 sequence INTEGER PRIMARY KEY, run TEXT, task TEXT, state TEXT, at INTEGER);
CREATE TRIGGER IF NOT EXISTS new_run AFTER INSERT ON runs BEGIN
 INSERT INTO events VALUES(NULL,new.id,NULL,new.state,unixepoch()); END;
CREATE TRIGGER IF NOT EXISTS run_state AFTER UPDATE OF state ON runs BEGIN
 INSERT INTO events VALUES(NULL,new.id,NULL,new.state,unixepoch()); END;
CREATE TRIGGER IF NOT EXISTS new_attempt AFTER INSERT ON attempts BEGIN
 INSERT INTO events VALUES(NULL,new.run,new.task,new.state,unixepoch()); END;
CREATE TRIGGER IF NOT EXISTS attempt_state AFTER UPDATE OF state ON attempts BEGIN
 INSERT INTO events VALUES(NULL,new.run,new.task,new.state,unixepoch());
 UPDATE work SET state=new.state WHERE run=new.run AND task=new.task AND subject=new.subject;
 END;`

func openLedger(dir string, readOnly bool) (*ledger, error) {
	path, err := filepath.Abs(filepath.Join(dir, "reviews.sqlite"))
	if err != nil {
		return nil, err
	}
	if !readOnly {
		if err = os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if err == nil {
			if err = file.Close(); err != nil {
				return nil, err
			}
		} else if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	info, err := os.Lstat(path)
	if readOnly && errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("ledger must be a private regular file")
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "_busy_timeout=10000&_foreign_keys=on&_txlock=immediate"}
	if readOnly {
		u.RawQuery += "&mode=ro"
	}
	db, err := sql.Open("sqlite3", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if !readOnly {
		if _, err = db.Exec(schema); err != nil {
			return nil, errors.Join(err, db.Close())
		}
	}
	return &ledger{db: db}, nil
}

func (l *ledger) begin(snapshots []string, budget int) error {
	data, err := json.Marshal(snapshots)
	if err != nil {
		return err
	}
	l.run = rand.Text()
	_, err = l.db.Exec("INSERT INTO runs(id,created,state,snapshots,budget) VALUES(?,unixepoch(),'active',?,?)", l.run, data, budget)
	return err
}

func (l *ledger) register(tasks []task) error {
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, t := range tasks {
		state := "pending"
		if t.cached != nil {
			state = "reused"
		}
		if _, err := tx.Exec("INSERT OR IGNORE INTO work VALUES(?,?,?,?,?,?)", l.run, t.key, t.unit.name, t.provider, t.role, state); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Transactions never span provider calls. The worker is killed after five
// minutes, before its six-minute reservation expires.
func (l *ledger) lease(t *task) (string, error) {
	tx, err := l.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	// Another run may have finished while this task waited in the queue.
	// Check under the same write lock as the reservation.
	if err = t.readEvidence(tx.QueryRow); err != nil {
		return "", err
	}
	if t.cached != nil {
		if _, err = tx.Exec("UPDATE work SET state='reused' WHERE run=? AND task=? AND subject=?", l.run, t.key, t.unit.name); err != nil {
			return "", err
		}
		return "", tx.Commit()
	}
	if _, err = tx.Exec("UPDATE attempts SET state='expired' WHERE task=? AND state='leased' AND expires<=unixepoch()", t.key); err != nil {
		return "", err
	}
	r, err := tx.Exec("UPDATE runs SET spent=spent+1 WHERE id=? AND state='active' AND spent<budget", l.run)
	if err != nil {
		return "", err
	}
	if n, err := r.RowsAffected(); err != nil || n != 1 {
		return "", errors.New("run inactive or budget exhausted")
	}
	token := rand.Text()
	r, err = tx.Exec("INSERT OR IGNORE INTO attempts VALUES(?,?,?,?,unixepoch()+360,'leased',NULL)", token, l.run, t.key, t.unit.name)
	if err != nil {
		return "", err
	}
	if n, err := r.RowsAffected(); err != nil || n != 1 {
		return "", errors.New("review already leased")
	}
	if _, err = tx.Exec("UPDATE work SET state='leased' WHERE run=? AND task=? AND subject=?", l.run, t.key, t.unit.name); err != nil {
		return "", err
	}
	return token, tx.Commit()
}

func (l *ledger) submit(t task, token string, a attempt, findings []finding) error {
	usage, err := json.Marshal(a)
	if err != nil {
		return err
	}
	state := "submitted"
	if a.Error != "" {
		state = "failed"
	}
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := tx.Exec(`UPDATE attempts SET state=?,usage=? WHERE token=? AND run=? AND task=? AND state='leased'
 AND expires>unixepoch() AND EXISTS(SELECT 1 FROM runs WHERE id=? AND state='active')`, state, usage, token, l.run, t.key, l.run)
	if err != nil {
		return err
	}
	if n, err := r.RowsAffected(); err != nil || n != 1 {
		return errors.New("expired or superseded review")
	}
	if a.Error == "" {
		data, err := json.Marshal(review{Findings: findings})
		if err != nil {
			return err
		}
		if _, err = tx.Exec("INSERT OR REPLACE INTO evidence VALUES(?,?,?, ?,?)", t.key, token, time.Now().UnixNano(), data, digest(data)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (t *task) readEvidence(query func(string, ...any) *sql.Row) error {
	if t.ttl == 0 {
		return nil
	}
	var data []byte
	var checksum string
	now := time.Now()
	err := query("SELECT data,checksum FROM evidence WHERE task=? AND created>? AND created<=?", t.key, now.Add(-t.ttl).UnixNano(), now.UnixNano()).Scan(&data, &checksum)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if checksum != digest(data) {
		return errors.New("cached evidence checksum mismatch")
	}
	t.cached, err = validate(string(data), t.unit.sources)
	if err == nil && t.role == "challenge" {
		err = verdict(t.cached)
	}
	if err != nil {
		return fmt.Errorf("invalid review cache, rerun with -refresh: %w", err)
	}
	return nil
}

func (l *ledger) finish(data []byte, partial bool) error {
	state := "complete"
	if partial {
		state = "partial"
	}
	r, err := l.db.Exec("UPDATE runs SET report=?,checksum=?,state=? WHERE id=? AND state='active'", data, digest(data), state, l.run)
	if err != nil {
		return err
	}
	if n, err := r.RowsAffected(); err != nil || n != 1 {
		return errors.New("run already closed")
	}
	return nil
}

func (l *ledger) recover(id string) ([]byte, error) {
	if l == nil {
		return nil, errors.New("no ledger found")
	}
	var data []byte
	var checksum string
	if err := l.db.QueryRow("SELECT report,checksum FROM runs WHERE id=? AND report IS NOT NULL", id).Scan(&data, &checksum); err != nil {
		return nil, fmt.Errorf("no saved report for run %s: %w", id, err)
	}
	if digest(data) != checksum {
		return nil, errors.New("report checksum mismatch")
	}
	return data, nil
}
