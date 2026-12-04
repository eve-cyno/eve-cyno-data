package tools

import (
	"sync"
	"testing"

	"eve-cyno.dev/go/data/industry/embedded"
)

func embeddedPackForTest() []byte { return embedded.Pack }

func resetIndustryDataForTest(t *testing.T) {
	t.Helper()
	clear := func() {
		startupMu.Lock()
		startupLoading, startupData, startupErr = false, nil, nil
		startupMu.Unlock()
		embeddedOnce, embeddedData, embeddedErr = sync.Once{}, nil, nil
	}
	clear()
	t.Cleanup(clear)
}
