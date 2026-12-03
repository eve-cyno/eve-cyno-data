package industry

import (
	"container/heap"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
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
	PI PIPolicy
	// PINodes overrides PI for one product type id: the policy of a node is
	// PINodes[id] when set and not empty, else PI. The empty policy is
	// "bought", the default: PI is a leaf unless asked for.
	PINodes map[int32]PIPolicy
	// Leaf, when set, is asked for each manufacturing or reaction node: true
	// makes the type a leaf (bought) instead of expanding its recipe. A
	// planetary product is ruled by PI and PINodes, not by Leaf.
	Leaf      func(NodeKey) bool
	Invention bool
	// Decryptor is the decryptor type id every invention node consumes, 0 for none.
	Decryptor int32
	// Products maps a T1 blueprint to the T2 product picked for it, see
	// Data.PickInventor.
	Products map[int32]int32
	// CutCycles makes a recipe loop (an SDE recipe that needs its own
	// product, directly or through others) a marked node instead of
	// ErrCycle: the edge that re-enters the loop is dropped and its target
	// is flagged, and Plan blocks that node with recipe_cycle (ruling 1).
	CutCycles bool
}

// NodeKind is the kind of a graph node; the strings are the Plan node kinds
// and the Recipe kinds. The type and its seven values are frozen (doc.go).
type NodeKind string

const (
	KindManufacturing NodeKind = "manufacturing"
	KindReaction      NodeKind = "reaction"
	KindSchematic     NodeKind = "schematic"
	KindInvention     NodeKind = "invention"
	KindCopy          NodeKind = "copy"
	KindResearch      NodeKind = "research"
	KindLeaf          NodeKind = "leaf"
)

// ActivityID is an SDE industry activity id. A leaf and a schematic have
// activity 0.
type ActivityID int8

const (
	ActManufacturing ActivityID = 1
	ActResearchTE    ActivityID = 3
	ActResearchME    ActivityID = 4
	ActCopy          ActivityID = 5
	ActInvention     ActivityID = 8
	ActReaction      ActivityID = 11
)

// NodeKey is the identity of a graph node: (type id, activity), spec section
// 7.2. A manufacturing, reaction, schematic or leaf node is keyed by its
// product, an invention node by (T2 blueprint, 8), a copy node by
// (T1 blueprint, 5) and a research node by (blueprint, 3 or 4).
type NodeKey struct {
	Type     int32
	Activity ActivityID
}

// MarshalText writes the key as "<typeId>:<activityId>", the form of a JSON map key.
func (k NodeKey) MarshalText() ([]byte, error) {
	return []byte(strconv.FormatInt(int64(k.Type), 10) + ":" + strconv.FormatInt(int64(k.Activity), 10)), nil
}

// UnmarshalText reads the form MarshalText writes.
func (k *NodeKey) UnmarshalText(b []byte) error {
	t, a, ok := strings.Cut(string(b), ":")
	if !ok {
		return errors.New("node key must be <typeId>:<activityId>")
	}
	ti, err1 := strconv.ParseInt(t, 10, 32)
	ai, err2 := strconv.ParseInt(a, 10, 8)
	if err1 != nil || err2 != nil || ti < 0 || ai < 0 {
		return errors.New("node key must be <typeId>:<activityId>")
	}
	got := NodeKey{int32(ti), ActivityID(ai)}
	// Only the canonical form is a key: no sign, no leading zeros, no
	// negative id.
	if canon, _ := got.MarshalText(); string(canon) != string(b) {
		return errors.New("node key must be <typeId>:<activityId> in canonical form")
	}
	*k = got
	return nil
}

func (k NodeKey) less(o NodeKey) bool {
	if k.Type != o.Type {
		return k.Type < o.Type
	}
	return k.Activity < o.Activity
}

// EdgeType says what an edge carries.
type EdgeType uint8

const (
	// EdgeMaterial carries a material input. Depth and counts follow it.
	EdgeMaterial EdgeType = iota
	// EdgeBlueprint carries a blueprint requirement: a product to its
	// invention node, an invention node to its copy node.
	EdgeBlueprint
)

// GraphNode is one node of the recipe graph. Producer aliases pack data and is
// read-only; it is nil for a copy node. For KindInvention and KindCopy, TypeID
// is a blueprint type id (the T2 blueprint, the T1 blueprint).
type GraphNode struct {
	TypeID     int32
	Activity   ActivityID
	Kind       NodeKind
	Depth      int
	Producer   *Producer
	MarketOnly bool
	// Rebuild is the key of the recipe a leaf would be built by when a
	// decision says build; nil for a leaf with no recipe, and for every
	// other node.
	Rebuild *NodeKey

	core  bool // reachable from a target over material edges only
	cycle bool // re-entered over a recipe loop that CutCycles cut
}

// Key is the node identity.
func (n GraphNode) Key() NodeKey { return NodeKey{n.TypeID, n.Activity} }

// Graph holds the nodes in processing order: every consumer comes before each
// of its inputs; ties break by ascending (type id, activity).
type Graph struct {
	Nodes []GraphNode
}

// Counts are the engine section 2.2 counts. They follow material edges: invention
// and copy nodes and everything reached only through them are left out;
// Invention and Copies count those nodes.
type Counts struct {
	Manufacturing, Reactions, Schematics, Invention, Copies, Leaves, Types, Depth int
}

var (
	ErrUnknownType = errors.New("unknown type")
	ErrCycle       = errors.New("recipe cycle")
)

type gedge struct {
	to  NodeKey
	typ EdgeType
}

type gnode struct {
	node  GraphNode
	edges []gedge // distinct inputs, in recipe order
}

// Expand builds the recipe graph of the targets.
func Expand(d *Data, targets []Target, o ExpandOptions) (*Graph, error) {
	nodes := map[NodeKey]*gnode{}

	// pick is the recipe a type is built by, none when it is bought.
	// asPlanned false ignores the leaf decisions and the pi policy: the recipe
	// the type would have if the plan built it.
	pick := func(id int32, asPlanned bool) (Producer, bool) {
		pi := o.PI
		if v := o.PINodes[id]; v != "" {
			pi = v
		}
		for _, p := range d.Producers(id) {
			// PI is a leaf unless planned. A market-only type is a leaf
			// under any policy: it has no SDE source worth planning.
			if p.Kind == ProducerSchematic && (asPlanned && pi != PIPlanned || d.IsMarketOnly(id)) {
				continue
			}
			if asPlanned && o.Leaf != nil && p.Kind != ProducerSchematic && o.Leaf(NodeKey{id, ActivityID(p.Activity)}) {
				return Producer{}, false
			}
			return p, true
		}
		return Producer{}, false
	}
	choose := func(id int32) (Producer, bool) { return pick(id, true) }
	keyOf := func(id int32) NodeKey {
		if p, ok := choose(id); ok {
			return NodeKey{id, ActivityID(p.Activity)}
		}
		return NodeKey{id, 0}
	}
	addEdge := func(gn *gnode, k NodeKey, typ EdgeType) {
		for _, e := range gn.edges {
			if e.to == k {
				return
			}
		}
		gn.edges = append(gn.edges, gedge{k, typ})
	}

	buildProduct := func(id int32) *gnode {
		gn := &gnode{node: GraphNode{TypeID: id, Kind: KindLeaf}}
		p, ok := choose(id)
		if !ok {
			gn.node.MarketOnly = d.IsMarketOnly(id)
			// A leaf the policy or a decision bought still has a key a
			// decision to build can use. A market-only type has none: the pack
			// builder lists only types with no producer as market-only, and
			// the guard keeps a hand-made pack from contradicting that. A
			// schematic producer has activity 0, the key of a planetary
			// product.
			if !gn.node.MarketOnly {
				if rp, ok := pick(id, false); ok {
					k := NodeKey{id, ActivityID(rp.Activity)}
					gn.node.Rebuild = &k
				}
			}
			return gn
		}
		gn.node.Producer = &p
		gn.node.Kind = NodeKind(p.Kind)
		gn.node.Activity = ActivityID(p.Activity)
		for _, in := range p.Inputs {
			addEdge(gn, keyOf(in.Type), EdgeMaterial)
		}
		if o.Invention && p.Kind == ProducerManufacturing && !d.Seeded(p.BlueprintID) {
			if _, ok := d.Inventor(p.BlueprintID); ok {
				addEdge(gn, NodeKey{p.BlueprintID, ActInvention}, EdgeBlueprint)
			}
		}
		return gn
	}
	buildInvention := func(bp int32) *gnode {
		inv, _, _ := d.PickInventor(bp, o.Products)
		gn := &gnode{node: GraphNode{TypeID: bp, Activity: ActInvention, Kind: KindInvention, Producer: &inv}}
		for _, in := range inv.Inputs {
			if in.Type == inv.BlueprintID {
				continue // the Tech I original is reached through the copy node
			}
			addEdge(gn, keyOf(in.Type), EdgeMaterial)
		}
		if o.Decryptor != 0 {
			addEdge(gn, keyOf(o.Decryptor), EdgeMaterial)
		}
		if _, ok := d.CopyRecipe(inv.BlueprintID); ok {
			addEdge(gn, NodeKey{inv.BlueprintID, ActCopy}, EdgeBlueprint)
		} else {
			// No copy activity (a Tech III relic): each attempt consumes the
			// inventor itself, a plain material.
			addEdge(gn, keyOf(inv.BlueprintID), EdgeMaterial)
		}
		return gn
	}
	// buildCopy is the copy node of a Tech I blueprint. Its copy materials
	// (SDE activity 5, for example 13000's Data Sheets and R.Db) are material
	// inputs like any other, so their demand meets the demand of the same type
	// from elsewhere in the plan on one node.
	buildCopy := func(bp int32) *gnode {
		gn := &gnode{node: GraphNode{TypeID: bp, Activity: ActCopy, Kind: KindCopy}}
		cr, _ := d.CopyRecipe(bp)
		for _, m := range cr.Mats {
			addEdge(gn, keyOf(m.Type), EdgeMaterial)
		}
		return gn
	}
	get := func(k NodeKey) *gnode {
		if gn, ok := nodes[k]; ok {
			return gn
		}
		var gn *gnode
		switch k.Activity {
		case ActInvention:
			gn = buildInvention(k.Type)
		case ActCopy:
			gn = buildCopy(k.Type)
		default:
			gn = buildProduct(k.Type)
		}
		nodes[k] = gn
		return gn
	}

	targetKeys := map[NodeKey]bool{}
	for _, t := range targets {
		if _, ok := d.Type(t.TypeID); !ok {
			return nil, fmt.Errorf("%w: %d", ErrUnknownType, t.TypeID)
		}
		targetKeys[keyOf(t.TypeID)] = true
	}

	// Iterative DFS with colour marks; roots in ascending key for determinism.
	colour := map[NodeKey]uint8{} // 1 grey, 2 black
	type frame struct {
		gn  *gnode
		idx int
	}
	roots := make([]NodeKey, 0, len(targetKeys))
	for k := range targetKeys {
		roots = append(roots, k)
	}
	sort.Slice(roots, func(i, j int) bool { return roots[i].less(roots[j]) })
	for _, r := range roots {
		if colour[r] != 0 {
			continue
		}
		root := get(r)
		colour[r] = 1
		stack := []frame{{root, 0}}
		for len(stack) > 0 {
			f := &stack[len(stack)-1]
			if f.idx >= len(f.gn.edges) {
				colour[f.gn.node.Key()] = 2
				stack = stack[:len(stack)-1]
				continue
			}
			ck := f.gn.edges[f.idx].to
			f.idx++
			switch colour[ck] {
			case 1:
				if !o.CutCycles {
					return nil, fmt.Errorf("%w: type %d", ErrCycle, ck.Type)
				}
				// Cut the back edge and mark the re-entered node: the plan
				// blocks it, so no demand runs round the loop.
				f.idx--
				f.gn.edges = append(append([]gedge{}, f.gn.edges[:f.idx]...), f.gn.edges[f.idx+1:]...)
				nodes[ck].node.cycle = true
				continue
			case 2:
				continue
			}
			child := get(ck)
			colour[ck] = 1
			stack = append(stack, frame{child, 0})
		}
	}

	// core: reachable from a target over material edges only.
	var work []NodeKey
	for k := range targetKeys {
		nodes[k].node.core = true
		work = append(work, k)
	}
	for len(work) > 0 {
		k := work[len(work)-1]
		work = work[:len(work)-1]
		for _, e := range nodes[k].edges {
			if cn := nodes[e.to]; e.typ == EdgeMaterial && !cn.node.core {
				cn.node.core = true
				work = append(work, e.to)
			}
		}
	}

	// Kahn over consumer to input edges, min-heap on the key. Depth follows
	// material edges from core nodes; an invention or copy node is placed one
	// below its consumer, and a core node takes nothing from outside the core.
	indeg := make(map[NodeKey]int, len(nodes))
	for _, gn := range nodes {
		for _, e := range gn.edges {
			indeg[e.to]++
		}
	}
	h := &keyHeap{}
	for k := range nodes {
		if indeg[k] == 0 {
			heap.Push(h, k)
		}
	}
	order := make([]NodeKey, 0, len(nodes))
	for h.Len() > 0 {
		k := heap.Pop(h).(NodeKey)
		gn := nodes[k]
		order = append(order, k)
		for _, e := range gn.edges {
			cn := nodes[e.to]
			if (gn.node.core || !cn.node.core) && gn.node.Depth+1 > cn.node.Depth {
				cn.node.Depth = gn.node.Depth + 1
			}
			indeg[e.to]--
			if indeg[e.to] == 0 {
				heap.Push(h, e.to)
			}
		}
	}
	if len(order) != len(nodes) {
		return nil, fmt.Errorf("%w: unordered nodes remain", ErrCycle)
	}
	g := &Graph{Nodes: make([]GraphNode, 0, len(nodes))}
	for _, k := range order {
		g.Nodes = append(g.Nodes, nodes[k].node)
	}
	return g, nil
}

// Counts returns the engine section 2.2 counts.
func (g *Graph) Counts() Counts {
	var c Counts
	for _, n := range g.Nodes {
		switch n.Kind {
		case KindInvention:
			c.Invention++
			continue
		case KindCopy:
			c.Copies++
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

type keyHeap []NodeKey

func (h keyHeap) Len() int           { return len(h) }
func (h keyHeap) Less(i, j int) bool { return h[i].less(h[j]) }
func (h keyHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *keyHeap) Push(x any)        { *h = append(*h, x.(NodeKey)) }
func (h *keyHeap) Pop() any {
	old := *h
	n := len(old)
	x := old[n-1]
	*h = old[:n-1]
	return x
}
