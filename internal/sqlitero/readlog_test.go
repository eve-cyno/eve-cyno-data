package sqlitero

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// logCapture routes slog to a buffer for one test.
type logCapture struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (c *logCapture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.Write(p)
}

func (c *logCapture) lines() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := strings.TrimSpace(c.buf.String())
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func captureLog(t *testing.T) *logCapture {
	t.Helper()
	c := &logCapture{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(c, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return c
}

func openLogDB(t *testing.T, rows int) (*DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "r.sqlite")
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE readings (v INTEGER NOT NULL, pad TEXT)`)
	require.NoError(t, err)
	for i := 0; i < rows; i++ {
		_, err = db.Exec(`INSERT INTO readings VALUES (?, ?)`, i, strings.Repeat("x", 200))
		require.NoError(t, err)
	}
	require.NoError(t, db.Close())
	r, err := Open(path, 0, Options{Name: "testdb"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close() })
	return r, path
}

func TestReadLog_MissingColumnQueryLogsOnceAndStaysEmpty(t *testing.T) {
	c := captureLog(t)
	r, _ := openLogDB(t, 1)
	for i := 0; i < 5; i++ {
		rows, err := r.Query(`SELECT nope FROM readings WHERE v = ?`, 12345)
		require.Error(t, err)
		require.Nil(t, rows)
	}
	lines := c.lines()
	require.Len(t, lines, 1, "identical failures are logged once")
	require.Contains(t, lines[0], "testdb")
	require.Contains(t, lines[0], "no such column")
	require.Contains(t, lines[0], "SELECT nope FROM readings")
	require.NotContains(t, lines[0], "12345", "arguments never reach the log")
}

func TestReadLog_QueryRowScanErrorLogged_NoRowsNot(t *testing.T) {
	c := captureLog(t)
	r, _ := openLogDB(t, 1)

	var v int
	require.ErrorIs(t, r.QueryRow(`SELECT v FROM readings WHERE v = 99`).Scan(&v), sql.ErrNoRows)
	require.Empty(t, c.lines(), "no rows is normal")

	require.Error(t, r.QueryRow(`SELECT nope FROM readings`).Scan(&v))
	require.Len(t, c.lines(), 1)
}

func TestReadLog_NoRowsAndCleanIterationLogNothing(t *testing.T) {
	c := captureLog(t)
	r, _ := openLogDB(t, 3)
	rows, err := r.Query(`SELECT v FROM readings WHERE v > 100`)
	require.NoError(t, err)
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
	rows, err = r.Query(`SELECT v FROM readings`)
	require.NoError(t, err)
	n := 0
	for rows.Next() {
		var v int
		require.NoError(t, rows.Scan(&v))
		n++
	}
	require.Equal(t, 3, n)
	require.Empty(t, c.lines())
}

func TestReadLog_ScanTypeErrorLogged(t *testing.T) {
	c := captureLog(t)
	r, _ := openLogDB(t, 1)
	rows, err := r.Query(`SELECT pad FROM readings`)
	require.NoError(t, err)
	defer rows.Close()
	require.True(t, rows.Next())
	var v int
	require.Error(t, rows.Scan(&v))
	require.Len(t, c.lines(), 1)
}

func TestReadLog_DamagedFileLogsOnceAtEndOfIteration(t *testing.T) {
	c := captureLog(t)
	r, path := openLogDB(t, 400) // several pages
	// Damage a data page in place; page 1 (schema) stays valid.
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	require.NoError(t, err)
	st, err := f.Stat()
	require.NoError(t, err)
	require.Greater(t, st.Size(), int64(4096*4))
	_, err = f.WriteAt(bytes.Repeat([]byte{0xff}, 4096*2), 4096*2)
	require.NoError(t, err)
	require.NoError(t, f.Close())

	total := 0
	for i := 0; i < 3; i++ {
		rows, err := r.Query(`SELECT v, pad FROM readings`)
		if err != nil {
			continue
		}
		for rows.Next() {
			total++
		}
	}
	lines := c.lines()
	require.Len(t, lines, 1, "log: %v (read %d rows)", lines, total)
	require.Contains(t, lines[0], "SELECT v, pad FROM readings")
}

func TestReadLog_CancellationNeverLogged(t *testing.T) {
	c := captureLog(t)
	r, _ := openLogDB(t, 1)
	r.report("query", `SELECT 1`, context.Canceled)
	r.report("query", `SELECT 1`, fmt.Errorf("wrapped: %w", context.DeadlineExceeded))
	r.report("query", `SELECT 1`, sql.ErrNoRows)
	r.report("query", `SELECT 1`, nil)
	require.Empty(t, c.lines())
}

func TestReadLog_RepeatsAreLimitedAndResumeAfterWindow(t *testing.T) {
	c := captureLog(t)
	r, _ := openLogDB(t, 1)
	now := time.Unix(1_000_000, 0)
	r.SetClock(func() time.Time { return now })
	for i := 0; i < 100; i++ {
		_, _ = r.Query(`SELECT nope FROM readings`)
	}
	_, _ = r.Query(`SELECT other FROM readings`) // a different failure is not suppressed
	require.Len(t, c.lines(), 2)
	now = now.Add(2 * logRepeatWindow)
	_, _ = r.Query(`SELECT nope FROM readings`)
	lines := c.lines()
	require.Len(t, lines, 3)
	require.Contains(t, lines[2], "suppressed=99")
}

func TestReadLog_LongSQLIsShortened(t *testing.T) {
	c := captureLog(t)
	r, _ := openLogDB(t, 1)
	_, _ = r.Query("SELECT nope\n\t   FROM readings WHERE pad = '" + strings.Repeat("a", 500) + "'")
	lines := c.lines()
	require.Len(t, lines, 1)
	require.Less(t, len(lines[0]), 400)
	require.Contains(t, lines[0], "SELECT nope FROM readings")
}
