// sde/build/fuzzwork.go
//
// Fuzzwork HTTP client: discover the build id, list tables, stream CSV downloads.
//
// NOTE (2026-06-08): Fuzzwork reorganised its dump server. The per-table CSVs now
// live under /dump/latest/csv/ as plain .csv files (no longer .csv.bz2 under
// /dump/latest/), and the build version appears in the dated dump filenames
// (e.g. eve_3374020_20260607_185557.db.gz → build "3374020_20260607"). This
// client targets the new layout. Downloads stream — no full-file buffering.
package build

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const (
	fuzzworkBase   = "https://www.fuzzwork.co.uk/dump"
	fuzzworkLatest = fuzzworkBase + "/latest"
)

// buildRE extracts the build id from a dated dump filename in the latest/ index,
// e.g. "eve_3374020_20260607_185557.db.gz" → "3374020_20260607"
// (revision_date). RE2-safe.
var buildRE = regexp.MustCompile(`(\d+_\d{8})_\d{6}\.(?:db\.gz|sql\.gz|bak|pgdump)`)

// Fuzzwork is a thin HTTP client for the Fuzzwork SDE dump server.
// It is safe to share across goroutines.
type Fuzzwork struct {
	http      *http.Client
	userAgent string
	pin       string // a build id ("3754864_20261127") to read from its dated folder; "" reads latest/
}

// folderRE matches a dated dump folder link in the /dump/ index, e.g. "3754864_20261127_123006/".
var folderRE = regexp.MustCompile(`href="(\d+_\d{8})_(\d{6})/"`)

// NewFuzzwork returns a Fuzzwork client with a generous timeout for large downloads.
// userAgent is the project User-Agent (esi.ProjectUserAgent) sent with every request.
func NewFuzzwork(userAgent string) *Fuzzwork {
	return &Fuzzwork{
		http:      &http.Client{Timeout: 20 * time.Minute},
		userAgent: userAgent,
	}
}

// NewFuzzworkBuild is NewFuzzwork for one fixed build: the tables come from that build's dated
// folder (Fuzzwork keeps month-end builds and the recent ones), never from latest/. A build that
// Fuzzwork no longer keeps is an error, not a fall back to latest.
func NewFuzzworkBuild(userAgent, build string) *Fuzzwork {
	f := NewFuzzwork(userAgent)
	f.pin = build
	return f
}

// base returns the folder URL (no trailing slash) the tables are read from.
func (f *Fuzzwork) base(ctx context.Context) (string, error) {
	if f.pin == "" {
		return fuzzworkLatest, nil
	}
	body, err := f.getText(ctx, fuzzworkBase+"/")
	if err != nil {
		return "", fmt.Errorf("fuzzwork build %s: %w", f.pin, err)
	}
	for _, m := range folderRE.FindAllStringSubmatch(body, -1) {
		if m[1] == f.pin {
			return fuzzworkBase + "/" + m[1] + "_" + m[2], nil
		}
	}
	return "", fmt.Errorf("fuzzwork build %s is not in the dump index (Fuzzwork no longer keeps it): if it is the pinned build, move the pin in sde/pinned_build.txt to a build it still has", f.pin)
}

// LatestBuild fetches the Fuzzwork latest index and returns the current build id
// (e.g. "3374020_20260607") parsed from the dated dump filenames.
func (f *Fuzzwork) LatestBuild(ctx context.Context) (string, error) {
	if f.pin != "" {
		if _, err := f.base(ctx); err != nil {
			return "", fmt.Errorf("fuzzwork LatestBuild: %w", err)
		}
		return f.pin, nil
	}
	body, err := f.getText(ctx, fuzzworkLatest+"/")
	if err != nil {
		return "", fmt.Errorf("fuzzwork LatestBuild: %w", err)
	}
	m := buildRE.FindStringSubmatch(body)
	if m == nil {
		return "", fmt.Errorf("fuzzwork LatestBuild: could not find build id in latest/ index")
	}
	return m[1], nil
}

// ListTables fetches the latest/csv index and returns the table names (without
// the ".csv" suffix) of every file present.
func (f *Fuzzwork) ListTables(ctx context.Context) ([]string, error) {
	base, err := f.base(ctx)
	if err != nil {
		return nil, fmt.Errorf("fuzzwork ListTables: %w", err)
	}
	body, err := f.getText(ctx, base+"/csv/")
	if err != nil {
		return nil, fmt.Errorf("fuzzwork ListTables: %w", err)
	}

	re := regexp.MustCompile(`href="([^"?][^"]*\.csv)"`)
	matches := re.FindAllStringSubmatch(body, -1)
	seen := make(map[string]struct{}, len(matches))
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		href := m[1]
		base := href
		if idx := strings.LastIndex(href, "/"); idx >= 0 {
			base = href[idx+1:]
		}
		name := strings.TrimSuffix(base, ".csv")
		if name == "" {
			continue
		}
		if _, dup := seen[name]; !dup {
			seen[name] = struct{}{}
			out = append(out, name)
		}
	}
	return out, nil
}

// DownloadTable returns a streaming io.ReadCloser of the named table's plain CSV.
// The caller MUST close the reader. (Fuzzwork now serves uncompressed .csv, so
// there is no decompression step.)
func (f *Fuzzwork) DownloadTable(ctx context.Context, name string) (io.ReadCloser, error) {
	base, err := f.base(ctx)
	if err != nil {
		return nil, fmt.Errorf("fuzzwork DownloadTable %q: %w", name, err)
	}
	url := base + "/csv/" + name + ".csv"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("fuzzwork DownloadTable %q: build request: %w", name, err)
	}
	req.Header.Set("User-Agent", f.userAgent)

	resp, err := f.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fuzzwork DownloadTable %q: %w", name, err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("fuzzwork DownloadTable %q: HTTP %d", name, resp.StatusCode)
	}
	// Fuzzwork's CSVs carry a UTF-8 BOM (EF BB BF). Left in place it corrupts the
	// first header column name (a BOM prefix on "typeID"), which silently zeroes
	// every first-column value (PK collapse). Strip it before the CSV parser sees it.
	return &bomReadCloser{r: stripBOM(resp.Body), body: resp.Body}, nil
}

// stripBOM returns a reader that skips a leading UTF-8 BOM if present.
func stripBOM(r io.Reader) io.Reader {
	br := bufio.NewReader(r)
	if b, err := br.Peek(3); err == nil && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		_, _ = br.Discard(3)
	}
	return br
}

// bomReadCloser reads from the BOM-stripped stream but closes the HTTP body.
type bomReadCloser struct {
	r    io.Reader
	body io.ReadCloser
}

func (b *bomReadCloser) Read(p []byte) (int, error) { return b.r.Read(p) }
func (b *bomReadCloser) Close() error               { return b.body.Close() }

// getText performs a GET and returns the response body as a string.
// Used only for small index-HTML pages.
func (f *Fuzzwork) getText(ctx context.Context, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", f.userAgent)

	resp, err := f.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
