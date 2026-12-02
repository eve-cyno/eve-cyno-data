//go:build !(js && wasm)

package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"time"

	"eve-cyno.dev/go/data/industry"
)

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// percentile is nearest-rank on a sorted slice.
func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	r := int(math.Ceil(p / 100 * float64(len(sorted))))
	if r < 1 {
		r = 1
	}
	return sorted[r-1]
}

// maxLine is the spec §5.3 params cap (2 MiB) plus the newline.
const maxLine = 2<<20 + 1

func main() {
	bench := flag.Int("bench", 0, "run each request N more times and report timings on stderr")
	flag.Parse()
	t0 := time.Now()
	h := newHandler(defaultLoad, industry.Plan)
	if _, err := h.pack(); err != nil {
		fmt.Fprintln(os.Stderr, "pack load failed:", err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "INFO packload_ms=%.3f\n", ms(time.Since(t0)))
	if err := run(h, os.Stdin, os.Stdout, *bench, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "industry-wasm:", err)
		os.Exit(1)
	}
}

// run answers one response line per request line. It returns the scanner error or the first
// write or flush error, wrapped.
func run(h *handler, r io.Reader, out io.Writer, bench int, stderr io.Writer) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 1<<20), maxLine)
	w := bufio.NewWriter(out)
	for sc.Scan() {
		line := append([]byte(nil), sc.Bytes()...)
		if len(line) == 0 {
			continue
		}
		t := time.Now()
		resp := h.handle(line)
		first := time.Since(t)
		if _, err := w.Write(resp); err != nil {
			return fmt.Errorf("write response: %w", err)
		}
		if err := w.WriteByte('\n'); err != nil {
			return fmt.Errorf("write response: %w", err)
		}
		if bench > 0 {
			runs := make([]float64, bench)
			for i := range runs {
				s := time.Now()
				h.handle(line)
				runs[i] = ms(time.Since(s))
			}
			sort.Float64s(runs)
			id := reqID(line)
			fmt.Fprintf(stderr, "BENCH %s n=%d first_ms=%.3f median_ms=%.3f p95_ms=%.3f bytes=%d\n",
				id, bench, ms(first), percentile(runs, 50), percentile(runs, 95), len(resp))
		}
	}
	// Flush what was answered before reporting a read error, so earlier responses are not lost.
	var errs []error
	if err := sc.Err(); err != nil {
		errs = append(errs, fmt.Errorf("read requests: %w", err))
	}
	if err := w.Flush(); err != nil {
		errs = append(errs, fmt.Errorf("flush responses: %w", err))
	}
	return errors.Join(errs...)
}
