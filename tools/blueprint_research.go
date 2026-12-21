package tools

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"eve-cyno.dev/go/data/esi"
	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/sde"
)

const (
	maxResearchBlueprints = 20
	maxResearchBatch      = 1000
	defaultResearchBatch  = 10
)

// researchRules are the fixed rules the numbers follow, sent with every answer.
var researchRules = []string{
	"Research time: the base research time of the blueprint times the level term (forum thread 420677 post 3; the Crius dev blog), reduced by the facility, Advanced Industry and implant terms.",
	"Job fee = 2 % x estimated item value x level term x (system cost index x structure x rig + facility tax + SCC surcharge); research SCC is 2 %.",
	"The research materials are bought once for the job and priced at adjusted prices (UNVERIFIED).",
	"One job per activity: the level steps and the whole-range job may differ by up to 1 s and 0.01 ISK per step (Revelation: 4 s over 10 steps).",
}

// researchUnverified lists the inputs of the numbers no in-game case has confirmed.
var researchUnverified = []string{
	"the research table (the level terms of the step times)",
	"research_base (the base research time in the SDE recipe)",
	"research SCC surcharge of 2 %",
	"basePrice equals the NPC sell price of a seeded blueprint",
	"that Advanced Industry shortens research time",
}

// getBlueprintResearch prices the research of blueprints to an ME and TE level: the job fee and time
// per blueprint and per level step, the BPO's NPC price, and the material saving of each ME level.
// Parsing and the ESI reads run before the planner slot; the plan calls hold one slot for the whole
// call. A rejected argument answers as text, an entry that cannot be researched as an entry error.
func getBlueprintResearch(ctx context.Context, c *Client, s *sde.SDE, args map[string]any) (string, *BlueprintResearch, error) {
	d, err := industryData()
	if err != nil {
		return industryDataMessage(err), nil, nil
	}
	if !s.Available() {
		return "SDE not loaded - blueprint research unavailable.", nil, nil
	}
	req, err := parseResearchRequest(args)
	if err != nil {
		return badResearchText(err)
	}
	res, err := resolveProductionRequest(ctx, s, d, req.base)
	if err != nil {
		return badResearchText(err)
	}
	if res.SystemID == 0 {
		res.SystemID = explicitIndexSystemID
		res.Manufacturing.SystemID = explicitIndexSystemID
	}
	fac := res.Manufacturing

	entries := make([]BlueprintResearchEntry, len(req.names))
	var todo []researchEntry
	var at []int
	firstOf := map[int32]string{} // blueprint -> the first query that named it
	for i, n := range req.names {
		e, err := newResearchEntry(s, d, n)
		if err != nil {
			entries[i] = BlueprintResearchEntry{Query: n, Error: err.Error(), Warnings: []ResearchWarning{}}
			continue
		}
		if first, dup := firstOf[e.Blueprint]; dup {
			entries[i] = BlueprintResearchEntry{Query: n, Error: "duplicate of " + first, Warnings: []ResearchWarning{}}
			continue
		}
		firstOf[e.Blueprint] = n
		todo = append(todo, e)
		at = append(at, i)
	}

	sp := researchSpec{MEFrom: int64(req.meFrom), METo: int64(req.meTo), TEFrom: int64(req.teFrom / 2), TETo: int64(req.teTo / 2),
		Batch: int64(req.batch), Facility: fac, Skills: res.Skills, Alpha: req.base.Alpha}

	var (
		notes      = append([]string{}, res.Notes...)
		pricesAsOf time.Time
		indexAsOf  time.Time
		systemName string
	)
	if req.base.System != "" {
		systemName = req.base.System
		if canon := s.GetSystemName(int(res.SystemID)); canon != nil {
			systemName = *canon
		}
	}
	if len(todo) > 0 {
		if c != nil {
			snap, err := c.prices.snapshot(ctx, c.esiClient())
			switch {
			case err != nil && ctx.Err() != nil:
				return "", nil, err
			case err != nil:
				notes = append(notes, "ESI prices are unavailable: the fees and material values could not be computed.")
			default:
				pricesAsOf = snap.AsOf
				sp.Adjusted = map[int32]int64{}
				for id, v := range snap.Adjusted {
					sp.Adjusted[int32(id)] = toHundredths(v)
				}
			}
		} else {
			notes = append(notes, "ESI prices are unavailable: the fees and material values could not be computed.")
		}
		switch {
		case req.base.CostIndexSet:
			sp.IndexE4, sp.IndexGiven = indexToE4(req.base.CostIndex), true
		case req.base.System != "" && c != nil:
			idx, asOf, ok, ierr := industryCostIndices(ctx, c, int(res.SystemID))
			switch {
			case ierr != nil && (errors.Is(ierr, esi.ErrBackedOff) || ctx.Err() != nil):
				return "", nil, ierr
			case ierr == nil && ok:
				me, meOK := idx[4]
				te, teOK := idx[3]
				if meOK && teOK {
					sp.IndexE4, sp.TEIndexE4, sp.TEIndexSet, sp.IndexGiven = me, te, true, true
					indexAsOf = asOf
				}
			}
		}
		if !sp.IndexGiven && req.base.System != "" {
			notes = append(notes, "the live research cost index of the system is unavailable; give system_cost_index.")
		}
	}
	if packBuild, current, stale := industryDataStale(d); stale {
		notes = append(notes, fmt.Sprintf("The industry data was built from SDE build %s, but the SDE is now build %s; recipes and blueprints may differ until the data is rebuilt.", packBuild, current))
	}

	var computed []BlueprintResearchEntry
	if len(todo) > 0 {
		text, out, err := withPlannerSlot(ctx, func() (string, []BlueprintResearchEntry, error) {
			out, err := planBlueprintResearch(d, s, todo, sp)
			return "", out, err
		})
		if err != nil {
			return "", nil, err
		}
		if text != "" {
			return text, nil, nil // the planner is busy
		}
		computed = out
	}
	for k, i := range at {
		entries[i] = computed[k]
	}

	if sp.Adjusted == nil && len(todo) > 0 {
		notes = append(notes, "no adjusted prices: the research fees are missing.")
	}
	notes = append(notes,
		"Totals count one job per activity: ME and TE research of one blueprint run one after the other, several blueprints run in parallel; the per-level steps are for comparison only.",
		"The BPO market price is not here: get_market_price has it.")
	totals := researchTotals(entries)
	if !sp.IndexGiven {
		note := "index not given: ISK without the system index part"
		if totals.IskPerIndexPct != nil {
			note += fmt.Sprintf("; add %s ISK per 1 %% index", commaFloat(*totals.IskPerIndexPct))
		} else {
			note += "; the ISK per 1 % index is not available without the fees"
		}
		notes = append([]string{note}, notes...)
	}
	out := &BlueprintResearch{
		EngineVersion: industry.EngineVersion, SDEBuild: d.SDEBuild(),
		Facility: chainFacility(d, fac, systemName), SkillsGiven: req.base.SkillsSet,
		Blueprints: entries, Notes: notes, Rules: researchRules, Unverified: researchUnverified,
	}
	if !pricesAsOf.IsZero() {
		out.PricesAsOf = dateOnly(pricesAsOf)
	}
	if !indexAsOf.IsZero() {
		out.IndexAsOf = dateOnly(indexAsOf)
	}
	if systemName != "" {
		out.System = &systemName
	}
	out.Totals = totals
	return renderBlueprintResearch(out, sp), out, nil
}

// researchRequest is the parsed request.
type researchRequest struct {
	names        []string
	meFrom, meTo int
	teFrom, teTo int // TE percent, even
	batch        int
	base         productionRequestV2
}

func parseResearchRequest(args map[string]any) (researchRequest, error) {
	r := researchRequest{meTo: 10, teTo: 20, batch: defaultResearchBatch}
	names, err := stringList(args["blueprints"], "blueprints", maxResearchBlueprints)
	if err != nil {
		return r, err
	}
	if len(names) == 0 {
		return r, badRequest("blueprints: required, 1 to %d names.", maxResearchBlueprints)
	}
	r.names = names
	read := func(key string, lo, hi int, dst *int) error {
		v, ok, err := intParam(args, key, key, lo, hi)
		if err != nil {
			return err
		}
		if ok {
			*dst = v
		}
		return nil
	}
	for _, p := range []struct {
		key    string
		lo, hi int
		dst    *int
	}{{"me_from", 0, 10, &r.meFrom}, {"me_to", 0, 10, &r.meTo}, {"te_from", 0, 20, &r.teFrom}, {"te_to", 0, 20, &r.teTo},
		{"batch_runs", 1, maxResearchBatch, &r.batch}} {
		if err := read(p.key, p.lo, p.hi, p.dst); err != nil {
			return r, err
		}
	}
	if r.meFrom > r.meTo {
		return r, badRequest("me_from: %d is above me_to %d.", r.meFrom, r.meTo)
	}
	if r.teFrom > r.teTo {
		return r, badRequest("te_from: %d is above te_to %d.", r.teFrom, r.teTo)
	}
	for _, p := range []struct {
		key string
		v   int
	}{{"te_from", r.teFrom}, {"te_to", r.teTo}} {
		if p.v%2 != 0 {
			return r, badRequest("%s: TE research goes in steps of 2 percent (level = TE / 2); %d is odd.", p.key, p.v)
		}
	}
	if r.meFrom == r.meTo && r.teFrom == r.teTo {
		return r, badRequest("nothing to research: me_from equals me_to and te_from equals te_to.")
	}

	b := productionRequestV2{Reactions: "buy", PI: "buy", Policy: "build", Runs: 1}
	if b.System, err = textParam(args, "system", "system"); err != nil {
		return r, err
	}
	if b.CostIndex, b.CostIndexSet, err = floatParam(args, "system_cost_index", 0, maxCostIndex); err != nil {
		return r, err
	}
	if b.TaxPct, b.TaxSet, err = floatParam(args, "facility_tax_pct", 0, maxFacilityTaxPct); err != nil {
		return r, err
	}
	if b.Facility, err = parseFacility(args["facility"], "facility"); err != nil {
		return r, err
	}
	if b.Skills, b.SkillsSet, err = parseSkills(args["skills"]); err != nil {
		return r, err
	}
	b.Alpha = boolParam(args, "alpha")
	r.base = b
	return r, nil
}

// badResearchText answers a rejected argument as plain text; any other error is a real error.
func badResearchText(err error) (string, *BlueprintResearch, error) {
	var bad *badRequestError
	if errors.As(err, &bad) {
		return strings.TrimSpace(bad.Msg), nil, nil
	}
	return "", nil, err
}

// renderBlueprintResearch is the answer text: one table per blueprint, the saving basis under it,
// then the totals and the notes. Numbers come from the typed result.
func renderBlueprintResearch(r *BlueprintResearch, sp researchSpec) string {
	var b strings.Builder
	perIdx := !sp.IndexGiven
	fmt.Fprintf(&b, "Blueprint research (engine %s, SDE build %s)", r.EngineVersion, r.SDEBuild)
	if r.Facility != nil {
		fmt.Fprintf(&b, ", facility: %s", facilityText(r.Facility))
	}
	b.WriteString(".\n")
	if r.PricesAsOf != "" {
		fmt.Fprintf(&b, "ESI adjusted prices as of %s.", r.PricesAsOf)
	}
	if r.IndexAsOf != "" {
		fmt.Fprintf(&b, " Cost index as of %s.", r.IndexAsOf)
	}
	if !r.SkillsGiven {
		b.WriteString(" Skills not given: level 0, no implants.")
	}
	b.WriteString("\n")
	for _, e := range r.Blueprints {
		b.WriteString("\n")
		if e.Error != "" {
			fmt.Fprintf(&b, "%s: %s\n", e.Query, e.Error)
			continue
		}
		fmt.Fprintf(&b, "## %s (makes %s, tech %d)\n", e.Blueprint.Name, e.Product.Name, e.TechLevel)
		if e.BPO != nil {
			if e.BPO.NPCPriceISK != nil {
				fmt.Fprintf(&b, "BPO: SDE base price %s ISK; %s.\n", commaFloat(*e.BPO.NPCPriceISK), e.BPO.Note)
			} else {
				fmt.Fprintf(&b, "BPO: %s.\n", e.BPO.Note)
			}
		}
		if e.Tech2 != nil {
			b.WriteString(e.Tech2.Note + "\n")
		}
		if e.ME != nil {
			fmt.Fprintf(&b, "ME %d -> %d: %s, %s.\n", e.ME.From, e.ME.To, researchDays(e.ME.TimeS), iskText(e.ME.ISK))
			head := "| level | days | ISK (M) | cumulative ISK (M) | saved per run (ISK) | saved at batch (ISK) | payback runs |"
			if perIdx {
				head += " ISK per 1 % index |"
			}
			b.WriteString(head + "\n")
			for _, l := range e.ME.Levels {
				pb := "-"
				if l.PaybackRuns != nil {
					pb = fmt.Sprint(*l.PaybackRuns)
				}
				saved, batch := "-", "-" // no price for an input: a 0 would read as "saves nothing"
				if l.MaterialSavedISKPerRun != nil {
					saved = commaFloat(*l.MaterialSavedISKPerRun)
				}
				if l.MaterialSavedISKAtBatch != nil {
					batch = commaFloat(*l.MaterialSavedISKAtBatch)
				}
				fmt.Fprintf(&b, "| ME %d | %s | %s | %s | %s | %s | %s |", l.Level, researchDays(l.TimeS), millionsText(l.ISK), millionsText(l.CumISK),
					saved, batch, pb)
				if perIdx && l.IskPerIndexPct != nil {
					fmt.Fprintf(&b, " %s |", commaFloat(*l.IskPerIndexPct))
				}
				b.WriteString("\n")
			}
			if len(e.ME.Levels) > 0 {
				fmt.Fprintf(&b, "Saving basis: %s (batch_runs %d).\n", e.ME.Levels[0].SavingBasis, sp.Batch)
			}
		}
		if e.TE != nil {
			fmt.Fprintf(&b, "TE %d%% -> %d%%: %s, %s.\n", e.TE.From, e.TE.To, researchDays(e.TE.TimeS), iskText(e.TE.ISK))
			head := "| level | days | ISK (M) | cumulative ISK (M) | manufacturing time saved per run (s) |"
			if perIdx {
				head += " ISK per 1 % index |"
			}
			b.WriteString(head + "\n")
			for _, l := range e.TE.Levels {
				fmt.Fprintf(&b, "| TE %d%% | %s | %s | %s | %.2f |", l.Level, researchDays(l.TimeS), millionsText(l.ISK), millionsText(l.CumISK), l.MfgTimeSavedSPerRun)
				if perIdx && l.IskPerIndexPct != nil {
					fmt.Fprintf(&b, " %s |", commaFloat(*l.IskPerIndexPct))
				}
				b.WriteString("\n")
			}
			b.WriteString("Manufacturing time saved is the base time times 2 % per level, before facility and skill terms.\n")
		}
		fmt.Fprintf(&b, "Total: %s, %s", researchDays(e.TotalTimeS), iskText(e.TotalISK))
		if e.IskPerIndexPct != nil {
			fmt.Fprintf(&b, " (plus %s ISK per 1 %% index)", commaFloat(*e.IskPerIndexPct))
		}
		b.WriteString(".\n")
		for _, w := range e.Warnings {
			fmt.Fprintf(&b, "Warning (%s): %s\n", w.Code, w.Detail)
		}
	}
	if t := r.Totals; t != nil {
		fmt.Fprintf(&b, "\nTotals: %s; %s in parallel, %s in one slot.", iskText(t.ISK), researchDays(t.TimeParallelS), researchDays(t.TimeOneSlotS))
		if t.IskPerIndexPct != nil {
			fmt.Fprintf(&b, " Plus %s ISK per 1 %% index.", commaFloat(*t.IskPerIndexPct))
		}
		b.WriteString("\n")
	}
	for _, n := range r.Notes {
		b.WriteString("Note: " + n + "\n")
	}
	b.WriteString("Unverified: " + strings.Join(r.Unverified, "; ") + ".\n")
	return strings.TrimRight(b.String(), "\n")
}

// iskText is an ISK amount with its unit, or "ISK unavailable" for a null fee.
func iskText(v *float64) string {
	if v == nil {
		return "ISK unavailable (no adjusted prices)"
	}
	return commaFloat(*v) + " ISK"
}

// millionsText is an ISK amount in millions for a table cell, "-" for a null fee.
func millionsText(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%.2f", *v/1e6)
}

func researchDays(sec int64) string { return fmt.Sprintf("%.2f d", float64(sec)/86400) }

// commaFloat formats an ISK amount with thousands separators and two decimals.
func commaFloat(v float64) string {
	return iskHundredths(int64(math.Round(v * 100)))
}
