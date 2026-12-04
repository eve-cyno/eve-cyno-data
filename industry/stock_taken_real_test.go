//go:build industrypack

package industry_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/industry/embedded"
	"eve-cyno.dev/go/data/industry/golden"
)

// The stock places of the synthetic stock (NPC station ids; any id will do).
const (
	realPlaceA int64 = 60003760
	realPlaceB int64 = 60008494
	realPlaceC int64 = 60011866
)

type realTakenJob struct {
	ID       string
	Runs     int64
	Inputs   []industry.PlanQty
	Outputs  []industry.PlanQty
	Facility string
}

type realTakenNode struct {
	Key  industry.NodeKey
	Runs int64
}

func realTakenView(r *industry.PlanResult) ([]realTakenJob, []realTakenNode) {
	js := make([]realTakenJob, 0, len(r.Jobs))
	for _, j := range r.Jobs {
		js = append(js, realTakenJob{j.ID, j.Runs, j.Inputs, j.Outputs, j.Facility})
	}
	ns := make([]realTakenNode, 0, len(r.Nodes))
	for _, n := range r.Nodes {
		ns = append(ns, realTakenNode{n.Key, n.Runs})
	}
	return js, ns
}

// realSyntheticStock stocks part of a plan made with no stock: half of every
// third bought type at A, a third of the demand of every second built
// manufacturing or reaction node at B, and the same at C, which is not
// listed.
func realSyntheticStock(r *industry.PlanResult) map[int64]map[int32]int64 {
	st := map[int64]map[int32]int64{realPlaceA: {}, realPlaceB: {}, realPlaceC: {}}
	for i, b := range r.BuyList {
		if i%3 == 0 && b.Quantity > 1 {
			st[realPlaceA][b.TypeID] = b.Quantity / 2
		}
	}
	built := 0
	for _, n := range r.Nodes {
		if n.Runs == 0 || (n.Kind != industry.KindManufacturing && n.Kind != industry.KindReaction) {
			continue
		}
		built++
		if built%2 == 0 && n.Demand > 2 {
			st[realPlaceB][n.TypeID] = n.Demand / 3
			st[realPlaceC][n.TypeID] = n.Demand
		}
	}
	return st
}

// The reproduction property on the five layer-7 requests: planning again
// with the stock limited to stockTaken gives the same jobs and node runs.
// With no stock the key is absent (the layer-7 goldens keep their bytes).
func TestStockTakenReal(t *testing.T) {
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())
	for _, c := range layer7Cases() {
		t.Run(c.name, func(t *testing.T) {
			base := realPlan(t, d, c.in)
			require.Nil(t, base.StockTaken)

			in := c.in
			in.StockPlaces = []int64{realPlaceA, realPlaceB}
			snap := industry.Snapshots{Stock: realSyntheticStock(base)}
			r, err := industry.Plan(d, in, snap)
			require.NoError(t, err)
			require.NotEmpty(t, r.StockTaken)
			byType := map[int32]int64{}
			for i, cl := range r.StockTaken {
				require.Positive(t, cl.Quantity)
				require.NotEqual(t, realPlaceC, cl.Place, "an unlisted place is never claimed")
				require.LessOrEqual(t, cl.Quantity, snap.Stock[cl.Place][cl.TypeID])
				if i > 0 {
					p := r.StockTaken[i-1]
					require.True(t, p.Place < cl.Place || (p.Place == cl.Place && p.TypeID < cl.TypeID), "sorted and unique")
				}
				byType[cl.TypeID] += cl.Quantity
			}
			nodeStock := map[int32]int64{}
			for _, n := range r.Nodes {
				if n.Stock > 0 {
					_, dup := nodeStock[n.TypeID]
					require.False(t, dup, "type %d nets stock at one node only", n.TypeID)
					nodeStock[n.TypeID] = n.Stock
				}
			}
			require.Equal(t, nodeStock, byType)

			basis := snap
			basis.Stock = map[int64]map[int32]int64{}
			for _, cl := range r.StockTaken {
				if basis.Stock[cl.Place] == nil {
					basis.Stock[cl.Place] = map[int32]int64{}
				}
				basis.Stock[cl.Place][cl.TypeID] = cl.Quantity
			}
			r2, err := industry.Plan(d, in, basis)
			require.NoError(t, err)
			j1, n1 := realTakenView(r)
			j2, n2 := realTakenView(r2)
			require.Equal(t, j1, j2, "the jobs are reproduced from stockTaken")
			require.Equal(t, n1, n2, "the node runs are reproduced from stockTaken")
			require.Equal(t, r.StockTaken, r2.StockTaken)
		})
	}
}
