package tools

import (
	"context"
	"strings"
	"time"

	"golang.org/x/sync/semaphore"
)

// domainConfig mirrors Python _DomainThrottle._config verbatim.
type domainConfig struct {
	maxConcurrent int64
	minInterval   time.Duration
}

// ESI is not a domain here: esi paces its own traffic (concurrency, spacing, rate-limit
// buckets, error limit).
var domainConfigs = map[string]domainConfig{
	// zKillboard's stated limit is 1 request/second (was 500 ms = 2 req/s).
	"zkill":       {1, 1000 * time.Millisecond},
	"janice":      {2, 100 * time.Millisecond},
	"frankfurter": {1, 0},
	"warbeacon":   {2, 100 * time.Millisecond},
	// br.evetools.org is a community site with no published limit: one request at a time.
	"evetools": {1, 100 * time.Millisecond},
	// EvE-Scout publishes no limit; the Thera cache already keeps it to one request per TTL.
	"evescout": {1, 0},
}

// domainState is the whole limiter state of one domain. Each domain owns its lock, so
// the last-request time lives here and not in a map shared by all domains.
type domainState struct {
	sem *semaphore.Weighted
	// lock is a 1-slot channel used as a context-aware mutex; it guards last.
	lock chan struct{}
	last time.Time
}

// Throttle is a per-domain rate limiter (semaphore + min-spacing).
type Throttle struct {
	// domains is filled by NewThrottle and never written afterwards, so concurrent
	// reads need no lock.
	domains map[string]*domainState
}

// NewThrottle creates a Throttle matching the Python singleton.
func NewThrottle() *Throttle {
	t := &Throttle{domains: make(map[string]*domainState, len(domainConfigs))}
	for k, cfg := range domainConfigs {
		t.domains[k] = &domainState{
			sem:  semaphore.NewWeighted(cfg.maxConcurrent),
			lock: make(chan struct{}, 1),
		}
	}
	return t
}

// Acquire blocks until the domain slot is available and the min-interval has elapsed.
// Returns a release function that must be called when the request is done.
// Unknown domains are not throttled (mirrors Python "no throttling" path).
func (t *Throttle) Acquire(ctx context.Context, url string) (release func(), err error) {
	domain := DomainFor(url)
	d, ok := t.domains[domain]
	if !ok {
		return func() {}, nil
	}
	sem := d.sem
	if err := sem.Acquire(ctx, 1); err != nil {
		return nil, err
	}
	cfg := domainConfigs[domain]
	if cfg.minInterval > 0 {
		mu := d.lock
		select {
		case mu <- struct{}{}:
		case <-ctx.Done():
			sem.Release(1)
			return nil, ctx.Err()
		}
		// select picks randomly when both cases are ready: an already-cancelled ctx must never succeed.
		if err := ctx.Err(); err != nil {
			<-mu
			sem.Release(1)
			return nil, err
		}
		gap := time.Since(d.last)
		if gap < cfg.minInterval {
			timer := time.NewTimer(cfg.minInterval - gap)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				<-mu
				sem.Release(1)
				return nil, ctx.Err()
			}
		}
		d.last = time.Now()
		<-mu
	}
	return func() { sem.Release(1) }, nil
}

// DomainFor maps a URL to its throttle domain key. Mirrors Python _domain_for(url).
func DomainFor(url string) string {
	switch {
	case strings.Contains(url, "zkillboard.com"):
		return "zkill"
	case strings.Contains(url, "janice.e-351.com"):
		return "janice"
	case strings.Contains(url, "frankfurter.dev"):
		return "frankfurter"
	case strings.Contains(url, "warbeacon.net"):
		return "warbeacon"
	case strings.Contains(url, "br.evetools.org"):
		return "evetools"
	case strings.Contains(url, "api.eve-scout.com"):
		return "evescout"
	default:
		return ""
	}
}
