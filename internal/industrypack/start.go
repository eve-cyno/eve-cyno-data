package industrypack

import (
	"fmt"
	"log/slog"
	"time"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/tools"
)

// industrySink is where the startup build reports; tools implements it (toolsIndustrySink).
type industrySink interface {
	Begin()
	Set(*industry.Data)
	Fail(error)
}

type toolsIndustrySink struct{}

func (toolsIndustrySink) Begin()               { tools.BeginIndustryDataBuild() }
func (toolsIndustrySink) Set(d *industry.Data) { tools.SetIndustryData(d) }
func (toolsIndustrySink) Fail(err error)       { tools.FailIndustryData(err) }

// StartFromSDE starts the background build of the industry pack from the SDE for the tools
// (get_production_chain). Both servers that serve the tool call it: cmd/dataapi and cmd/mcp.
func StartFromSDE(sdePath string, log *slog.Logger) {
	startIndustryData(sdePath, log, Load, toolsIndustrySink{})
}

// startIndustryData builds the industry pack from the SDE volume in a background
// goroutine (about 4 s, 45 MB RSS on SDE 3682781_20261110). Until it is done the tool
// answers "industry data is loading". Without an SDE path there is nothing to build.
func startIndustryData(sdePath string, log *slog.Logger, load func(string) (*industry.Data, error), sink industrySink) {
	if sdePath == "" {
		return
	}
	sink.Begin()
	go func() {
		// A panic in the build must still end "loading": report it as a failure.
		defer func() {
			if r := recover(); r != nil {
				log.Error("industry data build panicked", "panic", r, "sde", sdePath)
				sink.Fail(fmt.Errorf("industry data build panicked: %v", r))
			}
		}()
		start := time.Now()
		d, err := load(sdePath)
		if err != nil {
			log.Error("industry data build failed", "error", err, "sde", sdePath)
			sink.Fail(err)
			return
		}
		sink.Set(d)
		log.Info("industry data ready", "sde_build", d.SDEBuild(), "took", time.Since(start).Round(time.Millisecond))
	}()
}
