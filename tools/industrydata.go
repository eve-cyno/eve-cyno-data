package tools

import (
	"errors"
	"sync"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/industry/embedded"
)

// The industry pack reaches the tools in one of two ways, and the tool code does not
// care which: the embedded pack (build tag industrypack, used by tests and the WASM
// bridge) or a pack that cmd/dataapi builds from its own SDE volume in the background
// at startup. The embedded pack is used until a pack built from the SDE is published
// with SetIndustryData: an embedded pack cannot follow a new SDE, so when the SDE build
// moves past the embedded pack's build, the SDE-built pack replaces it (internal/industrypack).

var (
	errIndustryDataMissing = errors.New("industry data is not in this build")
	errIndustryDataLoading = errors.New("industry data is loading")
)

var (
	embeddedOnce sync.Once
	embeddedData *industry.Data
	embeddedErr  error

	startupMu      sync.RWMutex
	startupData    *industry.Data
	startupErr     error
	startupLoading bool
	// staleCurrent is the SDE build label the SDE has moved on to while the pack in use was
	// built from an older one; empty when the pack is current.
	staleCurrent string
)

// industryData returns the loaded industry data. errIndustryDataLoading means the
// startup build is still running; errIndustryDataMissing means neither source exists.
func industryData() (*industry.Data, error) {
	startupMu.RLock()
	defer startupMu.RUnlock()
	if len(embedded.Pack) > 0 && startupData == nil {
		embeddedOnce.Do(func() { embeddedData, embeddedErr = industry.LoadPack(embedded.Pack) })
		return embeddedData, embeddedErr
	}
	switch {
	case startupData != nil:
		return startupData, nil
	case startupErr != nil:
		return nil, startupErr
	case startupLoading:
		return nil, errIndustryDataLoading
	}
	return nil, errIndustryDataMissing
}

// industryDataMessage is the answer text for an industryData error.
// A build error can carry a server path, so it never reaches the answer; it stays in the server log.
func industryDataMessage(err error) string {
	switch {
	case errors.Is(err, errIndustryDataMissing), errors.Is(err, errIndustryDataLoading):
		return err.Error()
	}
	return "industry data failed to build"
}

// BeginIndustryDataBuild marks the startup build as running: the tool answers
// "industry data is loading" until SetIndustryData or FailIndustryData.
func BeginIndustryDataBuild() {
	startupMu.Lock()
	defer startupMu.Unlock()
	startupLoading, startupData, startupErr = true, nil, nil
}

// SetIndustryData publishes the startup-built pack.
func SetIndustryData(d *industry.Data) {
	startupMu.Lock()
	defer startupMu.Unlock()
	startupLoading, startupData, startupErr = false, d, nil
	staleCurrent = ""
}

// IndustryDataBuild is the SDE build label of the industry pack in use; empty when there is none.
func IndustryDataBuild() string {
	d, err := industryData()
	if err != nil || d == nil {
		return ""
	}
	return d.SDEBuild()
}

// MarkIndustryDataStale records the SDE build the SDE has moved on to while the pack in use is
// older (current is "" for a pack that is up to date). While it is set, every get_production_chain
// answer carries a warning that names both builds. SetIndustryData clears it.
func MarkIndustryDataStale(current string) {
	startupMu.Lock()
	defer startupMu.Unlock()
	staleCurrent = current
}

// industryDataStale returns the pack's build and the newer SDE build, when the pack is stale.
func industryDataStale(d *industry.Data) (packBuild, current string, stale bool) {
	startupMu.RLock()
	defer startupMu.RUnlock()
	if staleCurrent == "" || d == nil || d.SDEBuild() == staleCurrent {
		return "", "", false
	}
	return d.SDEBuild(), staleCurrent, true
}

// FailIndustryData records a failed startup build; the tool reports it.
func FailIndustryData(err error) {
	startupMu.Lock()
	defer startupMu.Unlock()
	startupLoading, startupData, startupErr = false, nil, err
}
