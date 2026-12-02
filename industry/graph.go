package industry

import (
	"container/heap"
	"errors"
	"fmt"
	"sort"
)

// Target is a type to build and how many of it.
type Target struct {
	TypeID   int32 `json:"typeId"`
	Quantity int64 `json:"quantity"`
}

// PIPolicy says whether planetary products are built from schematics or bought.
type PIPolicy string

const (
	PIPlanned PIPolicy = "planned"
	PIBought  PIPolicy = "bought"
)

// ExpandOptions are the recipe-graph options.
type ExpandOptions struct {
	PI        PIPolicy
	Invention bool
}

// NodeKind is the kind of a graph node; the strings are the Plan node kinds.
type NodeKind string

const (
	KindManufacturing NodeKind = "manufacturing"
	KindReaction      NodeKind = "reaction"
	KindSchematic     NodeKind = "schematic"
	KindInvention     NodeKind = "invention"
	KindLeaf          NodeKind = "leaf"
)

// GraphNode is one type in the recipe graph. Producer aliases pack data and is
// read-only. For KindInvention, TypeID is the invented blueprint's type id.
type GraphNode struct {
	TypeID     int32
	Kind       NodeKind
	Depth      int
	Producer   *Producer
	MarketOnly bool

	core bool // reachable from a target without passing through an invention
}

// Graph holds the nodes in processing order: every consumer comes before each
// of its inputs; ties break by ascending type id.
type Graph struct {
	Nodes []GraphNode
}

// Counts are the engine section 2.2 counts. Invention nodes and everything
// reached only through them are left out; Invention counts them.
type Counts struct {
	Manufacturing, Reactions, Schematics, Invention, Leaves, Types, Depth int
}

var (
	ErrUnknownType = errors.New("unknown type")
	ErrCycle       = errors.New("recipe cycle")
)

// unsourced lists the ten commodities with no source in the SDE (engine 2.3).
var unsourced = []int32{57442, 57443, 57444, 57445, 57446, 57447, 57448, 57449, 57451, 57452}

func isUnsourced(id int32) bool {
	for _, u := range unsourced {
		if u == id {
			return true
		}
	}
	return false
}

type gnode struct {
	node  GraphNode
	edges []int32 // distinct inputs, in recipe order
	inv   int32   // blueprint id of the invention stub edge, 0 when none
}

// Expand builds the recipe graph of the targets.
func Expand(d *Data, targets []Target, o ExpandOptions) (*Graph, error) {
	nodes := map[int32]*gnode{}
	isTarget := map[int32]bool{}

	build := func(id int32) *gnode {
		gn := &gnode{node: GraphNode{TypeID: id, Kind: KindLeaf}}
		p, ok := d.Producer(id)
		if ok && p.Kind == ProducerSchematic && o.PI == PIBought {
			ok = false
		}
		if !ok {
			gn.node.MarketOnly = isUnsourced(id)
			return gn
		}
		pc := p
		gn.node.Producer = &pc
		gn.node.Kind = NodeKind(p.Kind)
		seen := map[int32]bool{}
		add := func(t int32) {
			if !seen[t] {
				seen[t] = true
				gn.edges = append(gn.edges, t)
			}
		}
		for _, in := range p.Inputs {
			add(in.Type)
		}
		if o.Invention && p.Kind == ProducerManufacturing && !d.Seeded(p.BlueprintID) {
			if _, ok := d.Inventor(p.BlueprintID); ok {
				add(p.BlueprintID)
				gn.inv = p.BlueprintID
			}
		}
		return gn
	}
	buildInvention := func(bp int32) *gnode {
		inv, _ := d.Inventor(bp)
		gn := &gnode{node: GraphNode{TypeID: bp, Kind: KindInvention, Producer: &inv}}
		seen := map[int32]bool{}
		for _, in := range inv.Inputs {
			if !seen[in.Type] {
				seen[in.Type] = true
				gn.edges = append(gn.edges, in.Type)
			}
		}
		if !seen[inv.BlueprintID] {
			gn.edges = append(gn.edges, inv.BlueprintID)
		}
		return gn
	}
	get := func(id int32, parent *gnode) *gnode {
		if gn, ok := nodes[id]; ok {
			return gn
		}
		var gn *gnode
		if parent != nil && parent.inv == id {
			gn = buildInvention(id)
		} else {
			gn = build(id)
		}
		nodes[id] = gn
		return gn
	}

	for _, t := range targets {
		if _, ok := d.Type(t.TypeID); !ok {
			return nil, fmt.Errorf("%w: %d", ErrUnknownType, t.TypeID)
		}
		isTarget[t.TypeID] = true
	}

	// Iterative DFS with colour marks; roots in ascending id for determinism.
	colour := map[int32]uint8{} // 1 grey, 2 black
	type frame struct {
		gn  *gnode
		idx int
	}
	roots := make([]int32, 0, len(isTarget))
	for id := range isTarget {
		roots = append(roots, id)
	}
	sort.Slice(roots, func(i, j int) bool { return roots[i] < roots[j] })
	for _, r := range roots {
		if colour[r] != 0 {
			continue
		}
		root := get(r, nil)
		colour[r] = 1
		stack := []frame{{root, 0}}
		for len(stack) > 0 {
			f := &stack[len(stack)-1]
			if f.idx >= len(f.gn.edges) {
				colour[f.gn.node.TypeID] = 2
				stack = stack[:len(stack)-1]
				continue
			}
			cid := f.gn.edges[f.idx]
			f.idx++
			switch colour[cid] {
			case 1:
				return nil, fmt.Errorf("%w: type %d", ErrCycle, cid)
			case 2:
				continue
			}
			child := get(cid, f.gn)
			colour[cid] = 1
			stack = append(stack, frame{child, 0})
		}
	}

	// Kahn over consumer to input edges, min-heap on type id.
	indeg := make(map[int32]int, len(nodes))
	for id := range nodes {
		indeg[id] += 0
	}
	for _, gn := range nodes {
		for _, c := range gn.edges {
			indeg[c]++
		}
	}
	h := &idHeap{}
	for id, n := range indeg {
		if n == 0 {
			heap.Push(h, id)
		}
	}
	for id := range isTarget {
		nodes[id].node.core = true
	}
	g := &Graph{Nodes: make([]GraphNode, 0, len(nodes))}
	for h.Len() > 0 {
		id := heap.Pop(h).(int32)
		gn := nodes[id]
		g.Nodes = append(g.Nodes, gn.node)
		for _, c := range gn.edges {
			cn := nodes[c]
			if gn.node.Depth+1 > cn.node.Depth {
				cn.node.Depth = gn.node.Depth + 1
			}
			if gn.node.core && gn.node.Kind != KindInvention {
				cn.node.core = true
			}
			indeg[c]--
			if indeg[c] == 0 {
				heap.Push(h, c)
			}
		}
	}
	// g.Nodes holds copies taken before Depth and core settled; refresh them.
	for i := range g.Nodes {
		g.Nodes[i] = nodes[g.Nodes[i].TypeID].node
	}
	if len(g.Nodes) != len(nodes) {
		return nil, fmt.Errorf("%w: unordered nodes remain", ErrCycle)
	}
	return g, nil
}

// Counts returns the engine section 2.2 counts.
func (g *Graph) Counts() Counts {
	var c Counts
	for _, n := range g.Nodes {
		if n.Kind == KindInvention {
			c.Invention++
			continue
		}
		if !n.core {
			continue
		}
		switch n.Kind {
		case KindManufacturing:
			c.Manufacturing++
		case KindReaction:
			c.Reactions++
		case KindSchematic:
			c.Schematics++
		case KindLeaf:
			c.Leaves++
		}
		if n.Depth > c.Depth {
			c.Depth = n.Depth
		}
	}
	c.Types = c.Manufacturing + c.Reactions + c.Schematics + c.Leaves
	return c
}

type idHeap []int32

func (h idHeap) Len() int           { return len(h) }
func (h idHeap) Less(i, j int) bool { return h[i] < h[j] }
func (h idHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *idHeap) Push(x any)        { *h = append(*h, x.(int32)) }
func (h *idHeap) Pop() any {
	old := *h
	n := len(old)
	x := old[n-1]
	*h = old[:n-1]
	return x
}
