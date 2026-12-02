//go:build !(js && wasm)

package main

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// failingWriter fails on its failAt-th Write call (1-based).
type failingWriter struct {
	n, failAt int
}

func (f *failingWriter) Write(p []byte) (int, error) {
	f.n++
	if f.n >= f.failAt {
		return 0, errors.New("disk full")
	}
	return len(p), nil
}

func TestRunEchoesLines(t *testing.T) {
	calls := 0
	h := newHandler(miniLoad(t, &calls), okPlan)
	in := infoLine + "\n" + planLine + "\n" + `{"id":"x","op":"Nope"}` + "\n"
	var out, errOut bytes.Buffer
	require.NoError(t, run(h, strings.NewReader(in), &out, 0, &errOut))
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	require.Len(t, lines, 3)
	require.Contains(t, lines[0], `"id":"i1"`)
	require.Contains(t, lines[1], `"id":"p1"`)
	require.Contains(t, lines[2], `"id":"x"`)
	require.Contains(t, lines[2], "unknown_op")
}

func TestRunReturnsWriteError(t *testing.T) {
	calls := 0
	h := newHandler(miniLoad(t, &calls), okPlan)
	// Lines are large enough that the 4 KiB bufio writer flushes during the run.
	big := strings.Repeat("a", 3000)
	line := `{"id":"` + big + `","op":"Info"}` + "\n"
	in := strings.Repeat(line, 6)
	w := &failingWriter{failAt: 2}
	err := run(h, strings.NewReader(in), w, 0, io.Discard)
	require.Error(t, err)
	require.Contains(t, err.Error(), "disk full")
}

func TestRunReturnsScanError(t *testing.T) {
	calls := 0
	h := newHandler(miniLoad(t, &calls), okPlan)
	in := strings.Repeat("x", maxLine+10) + "\n"
	err := run(h, strings.NewReader(in), io.Discard, 0, io.Discard)
	require.ErrorIs(t, err, bufio.ErrTooLong)
}

func TestRunReturnsFlushError(t *testing.T) {
	calls := 0
	h := newHandler(miniLoad(t, &calls), okPlan)
	// One small response fits the 4 KiB buffer: only the final Flush reaches the writer.
	w := &failingWriter{failAt: 1}
	err := run(h, strings.NewReader(infoLine+"\n"), w, 0, io.Discard)
	require.Error(t, err)
	require.Contains(t, err.Error(), "flush responses")
	require.Contains(t, err.Error(), "disk full")
}

func TestRunFlushesBeforeScanError(t *testing.T) {
	calls := 0
	h := newHandler(miniLoad(t, &calls), okPlan)
	in := infoLine + "\n" + strings.Repeat("x", maxLine+10) + "\n"
	var out bytes.Buffer
	err := run(h, strings.NewReader(in), &out, 0, io.Discard)
	require.ErrorIs(t, err, bufio.ErrTooLong)
	require.Contains(t, out.String(), `"id":"i1"`)
}
