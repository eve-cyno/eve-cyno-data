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
// at startup. The embedded pack wins when present.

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
)

// industryData returns the loaded industry data. errIndustryDataLoading means the
// startup build is still running; errIndustryDataMissing means neither source exists.
func industryData() (*industry.Data, error) {
	if len(embedded.Pack) > 0 {
		embeddedOnce.Do(func() { embeddedData, embeddedErr = industry.LoadPack(embedded.Pack) })
		return embeddedData, embeddedErr
	}
	startupMu.RLock()
	defer startupMu.RUnlock()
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
}

// FailIndustryData records a failed startup build; the tool reports it.
func FailIndustryData(err error) {
	startupMu.Lock()
	defer startupMu.Unlock()
	startupLoading, startupData, startupErr = false, nil, err
}
