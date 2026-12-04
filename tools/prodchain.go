package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"eve-cyno.dev/go/data/esi"
	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/sde"
)

// getProductionChain answers get_production_chain on the industry engine: parse and resolve the
// request, read the live prices and cost indices the request asks for, plan with industry.Plan and
// render the plan (docs/superpowers/plans/2026-12-04-ind-m1b-plan.md section 4).
//
// Prices (ESI /markets/prices) are read only with include_cost or a system; the live cost indices
// (ESI /industry/systems) only with a system and no explicit system_cost_index. A rejected argument
// and an unready industry pack answer as text with no typed data. A back-off of ESI is an error
// (upstream_busy); any other ESI failure leaves the half out and the plan says what is missing.
//
// The whole call holds one of the planner's slots (prodChainLimit). A call that gets no slot within
// the wait answers prodChainBusyText as text, the way a rejected argument answers; one whose
// context ends while it waits returns the context's error.
func getProductionChain(ctx context.Context, c *Client, s *sde.SDE, args map[string]any) (string, *ProductionChain, error) {
	l := prodChainLimit
	ok, err := l.acquire(ctx)
	if err != nil {
		return "", nil, err
	}
	if !ok {
		return prodChainBusyText, nil, nil
	}
	defer l.release()
	if l.held != nil {
		l.held(l.inFlight.Load())
	}
	return planProductionChain(ctx, c, s, args)
}

// planProductionChain is getProductionChain with a planner slot held.
func planProductionChain(ctx context.Context, c *Client, s *sde.SDE, args map[string]any) (string, *ProductionChain, error) {
	d, err := industryData()
	if err != nil {
		return industryDataMessage(err), nil, nil
	}
	if !s.Available() {
		return "SDE not loaded — production chain unavailable.", nil, nil
	}
	req, removed, err := parseProductionRequest(args)
	if err != nil {
		return badRequestText(err)
	}
	res, err := resolveProductionRequest(ctx, s, d, req)
	if err != nil {
		return badRequestText(err)
	}
	if err := resolveProductionItem(s, d, &res); err != nil {
		return badRequestText(err)
	}
	in, err := buildPlanInput(d, res)
	if err != nil {
		return badRequestText(err)
	}

	var (
		snap       *priceSnapshot
		pricesAsOf time.Time
		live       map[int8]int64
		indexAsOf  time.Time
		systemName string
	)
	if res.SystemID != 0 && req.System != "" {
		systemName = req.System
		if canon := s.GetSystemName(int(res.SystemID)); canon != nil {
			systemName = *canon
		}
	}
	if c != nil && (req.IncludeCost || req.System != "") {
		if snap, err = c.prices.snapshot(ctx, c.esiClient()); err != nil {
			if ctx.Err() != nil {
				return "", nil, err
			}
			snap = nil // unavailable: the plan names what it could not price
		} else {
			pricesAsOf = snap.AsOf
		}
	}
	if c != nil && req.System != "" && !req.CostIndexSet {
		idx, asOf, ok, ierr := industryCostIndices(ctx, c, int(res.SystemID))
		switch {
		case ierr != nil:
			if errors.Is(ierr, esi.ErrBackedOff) || ctx.Err() != nil {
				return "", nil, ierr
			}
		case ok:
			live, indexAsOf = idx, asOf
		}
	}
	indices := productionIndices(req, live)
	// Prices are priced into the plan when asked for (include_cost) or when a system makes the fee
	// worth showing; either way buildSnapshots sends adjusted prices with them.
	snaps := buildSnapshots(snap, indices, res.SystemID, req.IncludeCost || req.System != "")
	plan, err := industry.Plan(d, in, snaps)
	if err != nil {
		return "", nil, fmt.Errorf("production chain: %w", err)
	}
	if err := checkPlanJobs(plan); err != nil {
		return badRequestText(err)
	}

	ri := chainRenderInput{
		SDE: s, Data: d, Req: res, Plan: plan, Removed: removed, Indices: indices,
		PricesAsOf: pricesAsOf, IndexAsOf: indexAsOf, SystemName: systemName,
		WithCost: req.IncludeCost,
	}
	if packBuild, current, stale := industryDataStale(d); stale {
		ri.Stale = fmt.Sprintf("The industry data was built from SDE build %s, but the SDE is now build %s; recipes and blueprints may differ until the data is rebuilt.", packBuild, current)
	}
	if snap != nil {
		if avg, ok := snap.Average[int(res.TypeID)]; ok {
			ri.ProductAvg = &avg
		}
	}
	text, chain := renderProductionChain(ri)
	return text, chain, nil
}

// badRequestText answers a rejected argument as plain text; any other error is a real error.
func badRequestText(err error) (string, *ProductionChain, error) {
	var bad *badRequestError
	if errors.As(err, &bad) {
		return strings.TrimSpace(bad.Msg), nil, nil
	}
	return "", nil, err
}
