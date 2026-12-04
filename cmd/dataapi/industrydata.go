package main

import (
	"log/slog"
	"time"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/internal/industrypack"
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

// startIndustryData builds the industry pack from the SDE volume in a background
// goroutine (about 4 s, 45 MB RSS on SDE 3682781_20261110). Until it is done the tool
// answers "industry data is loading". Without an SDE path there is nothing to build.
func startIndustryData(sdePath string, log *slog.Logger, load func(string) (*industry.Data, error), sink industrySink) {
	if sdePath == "" {
		return
	}
	sink.Begin()
	go func() {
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

func startIndustryDataFromSDE(sdePath string, log *slog.Logger) {
	startIndustryData(sdePath, log, industrypack.Load, toolsIndustrySink{})
}
