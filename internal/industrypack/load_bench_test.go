package industrypack

import (
	"os"
	"runtime"
	"testing"
)

// BenchmarkLoad measures the startup build dataapi runs: SDE file to loaded industry.Data.
// It reports the live heap after the build (HeapAlloc) and the heap the runtime reserved from the OS
// (HeapSys; reserved, not a peak) next to the time.
// It skips without EVE_CORE_SDE_PATH.
func BenchmarkLoad(b *testing.B) {
	path := os.Getenv("EVE_CORE_SDE_PATH")
	if path == "" {
		b.Skip("EVE_CORE_SDE_PATH unset")
	}
	for i := 0; i < b.N; i++ {
		d, err := Load(path)
		if err != nil {
			b.Fatal(err)
		}
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		b.ReportMetric(float64(m.HeapAlloc)/1e6, "heap-MB")
		b.ReportMetric(float64(m.HeapSys)/1e6, "heap-reserved-MB")
		runtime.KeepAlive(d)
	}
}
