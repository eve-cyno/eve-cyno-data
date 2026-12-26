package sde

import (
	"container/list"
	"database/sql"
	"log/slog"
	"slices"
	"strings"
)

// ResolveSystemName case-insensitively maps a system name to its solarSystemID.
func (s *SDE) ResolveSystemName(name string) *int {
	if !s.HasTable("mapSolarSystems") {
		return nil
	}
	var id int
	err := s.db.QueryRow(
		"SELECT solarSystemID FROM mapSolarSystems WHERE solarSystemName = ? COLLATE NOCASE",
		name).Scan(&id)
	if err != nil {
		return nil
	}
	return &id
}

// ResolveRegionName case-insensitively maps a region name to its regionID.
func (s *SDE) ResolveRegionName(name string) *int {
	if !s.HasTable("mapRegions") {
		return nil
	}
	var id int
	err := s.db.QueryRow(
		"SELECT regionID FROM mapRegions WHERE regionName = ? COLLATE NOCASE",
		name).Scan(&id)
	if err != nil {
		return nil
	}
	return &id
}

// GetRegionName resolves a regionID to its name, or nil if unknown.
func (s *SDE) GetRegionName(regionID int) *string {
	if !s.HasTable("mapRegions") {
		return nil
	}
	var name string
	if err := s.db.QueryRow("SELECT regionName FROM mapRegions WHERE regionID = ?", regionID).Scan(&name); err != nil {
		return nil
	}
	return &name
}

// GetSystemName resolves a solarSystemID to its name, or nil if unknown.
func (s *SDE) GetSystemName(solarSystemID int) *string {
	if !s.HasTable("mapSolarSystems") {
		return nil
	}
	var name string
	err := s.db.QueryRow(
		"SELECT solarSystemName FROM mapSolarSystems WHERE solarSystemID = ?",
		solarSystemID).Scan(&name)
	if err != nil {
		return nil
	}
	return &name
}

// GetSystemMetadata returns a full metadata dict for a solarSystemID.
func (s *SDE) GetSystemMetadata(systemID int) map[string]any {
	if !s.HasTable("mapSolarSystems") {
		return nil
	}
	var sysID, constellID, regionID int
	var sysName, constellName, regionName, secClass *string
	var security *float64
	var factionID *int
	err := s.db.QueryRow(`
		SELECT s.solarSystemID, s.solarSystemName, s.security, s.securityClass,
		       s.regionID, r.regionName, s.constellationID, c.constellationName,
		       s.factionID
		FROM mapSolarSystems s
		LEFT JOIN mapRegions r ON s.regionID = r.regionID
		LEFT JOIN mapConstellations c ON s.constellationID = c.constellationID
		WHERE s.solarSystemID = ?`, systemID).Scan(
		&sysID, &sysName, &security, &secClass,
		&regionID, &regionName, &constellID, &constellName,
		&factionID)
	if err != nil {
		return nil
	}
	return map[string]any{
		"system_id":          sysID,
		"system_name":        derefStr(sysName),
		"security":           derefFloat(security),
		"security_class":     derefStr(secClass),
		"region_id":          regionID,
		"region_name":        derefStr(regionName),
		"constellation_id":   constellID,
		"constellation_name": derefStr(constellName),
		"faction_id":         derefIntPtr(factionID),
	}
}

// GetSystemsInRegion returns systems in a region filtered by security range.
func (s *SDE) GetSystemsInRegion(regionID int, secMin, secMax float64) []map[string]any {
	if !s.HasTable("mapSolarSystems") {
		return nil
	}
	rows, err := s.db.Query(`
		SELECT solarSystemID, solarSystemName, security FROM mapSolarSystems
		WHERE regionID = ? AND security >= ? AND security <= ?
		ORDER BY security DESC, solarSystemName ASC`, regionID, secMin, secMax)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var result []map[string]any
	for rows.Next() {
		var sysID int
		var name string
		var sec *float64
		if err := rows.Scan(&sysID, &name, &sec); err != nil {
			continue
		}
		result = append(result, map[string]any{
			"system_id": sysID,
			"name":      name,
			"security":  derefFloat(sec),
		})
	}
	return result
}

// mapCaches holds the lazily-built adjacency and security maps. gen is the
// db generation they were built from; a hot-reloaded SDE file bumps it and the
// cache is rebuilt on next use.
type mapCaches struct {
	gen uint64
	adj map[int][]int
	sec map[int]float64
}

func (s *SDE) ensureMapCaches() *mapCaches {
	// acquire() first: it is where a due reload happens, so gen is current, and it
	// pins this generation until the cache is built.
	h, err := s.db.Acquire()
	if err != nil {
		return &mapCaches{adj: map[int][]int{}, sec: map[int]float64{}} // closed: empty, not cached
	}
	defer h.Release()
	s.mapMu.Lock()
	defer s.mapMu.Unlock()
	if s.mapCache != nil && s.mapCache.gen == h.Gen() {
		return s.mapCache
	}
	adj := make(map[int][]int)
	sec := make(map[int]float64)
	// eachRow logs a failed query, scan or iteration: an empty map here would otherwise
	// look like a universe without gates.
	eachRow(h.DB(), "system jumps", "SELECT fromSolarSystemID, toSolarSystemID FROM mapSolarSystemJumps", func(r *sql.Rows) error {
		var from, to int
		if err := r.Scan(&from, &to); err != nil {
			return err
		}
		adj[from] = append(adj[from], to)
		return nil
	})
	eachRow(h.DB(), "system security", "SELECT solarSystemID, security FROM mapSolarSystems", func(r *sql.Rows) error {
		var sysID int
		var security *float64
		if err := r.Scan(&sysID, &security); err != nil {
			return err
		}
		if security != nil {
			sec[sysID] = *security
		} else {
			sec[sysID] = 0.0
		}
		return nil
	})
	s.mapCache = &mapCaches{gen: h.Gen(), adj: adj, sec: sec}
	return s.mapCache
}

// GetJumpsPath runs BFS over mapSolarSystemJumps.
// Returns (path []int or nil, constraintSatisfied bool).
func (s *SDE) GetJumpsPath(fromSystemID, toSystemID int, preferHighSec bool) ([]int, bool) {
	return s.GetJumpsPathOpts(fromSystemID, toSystemID, RouteOptions{PreferHighSec: preferHighSec})
}

// ZarzakhSystemID is Zarzakh. EVE University wiki, "Zarzakh": entering it by a stargate locks the
// pilot to that gate for six hours. So a gate search never expands out of Zarzakh unless it
// started there (or the caller allows it); a route may still start or end there.
const ZarzakhSystemID = zarzakhSystemID

// gateLocked reports whether a search from origin must not leave system cur by any gate.
func gateLocked(cur, origin int, allowZarzakh bool) bool {
	return cur == ZarzakhSystemID && cur != origin && !allowZarzakh
}

// GateNeighbours returns the systems one stargate away from id.
func (s *SDE) GateNeighbours(id int) []int {
	if !s.HasTable("mapSolarSystemJumps") {
		return nil
	}
	return slices.Clone(s.ensureMapCaches().adj[id])
}

// RouteOptions shapes a gate-graph search.
type RouteOptions struct {
	PreferHighSec bool         // first try highsec only (security >= 0.45, the cut GetJumpsPath uses)
	Avoid         map[int]bool // systems never entered; the origin and destination are exempt
	// AllowZarzakh lets a route pass through Zarzakh. Off by default: see ZarzakhSystemID.
	AllowZarzakh bool
}

// GetJumpsPathOpts is GetJumpsPath with route options. The second result reports
// whether the highsec preference was satisfied (always true when not requested).
func (s *SDE) GetJumpsPathOpts(fromSystemID, toSystemID int, o RouteOptions) ([]int, bool) {
	preferHighSec := o.PreferHighSec
	if !s.HasTable("mapSolarSystemJumps") {
		return nil, true
	}
	if fromSystemID == toSystemID {
		return []int{fromSystemID}, true
	}
	mc := s.ensureMapCaches()

	bfs := func(highsecOnly bool) []int {
		visited := map[int]bool{fromSystemID: true}
		parents := map[int]int{}
		queue := list.New()
		queue.PushBack(fromSystemID)
		for queue.Len() > 0 {
			cur := queue.Front().Value.(int)
			queue.Remove(queue.Front())
			if cur == toSystemID {
				path := []int{cur}
				for {
					p, ok := parents[path[len(path)-1]]
					if !ok {
						break
					}
					path = append(path, p)
				}
				// reverse
				for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
					path[i], path[j] = path[j], path[i]
				}
				return path
			}
			if gateLocked(cur, fromSystemID, o.AllowZarzakh) {
				continue
			}
			neighbours := mc.adj[cur]
			if highsecOnly {
				// sort by descending security (mirrors Python sorted(neighbours, key=lambda n: -sec_lookup.get(n, 0.0)))
				sorted := make([]int, len(neighbours))
				copy(sorted, neighbours)
				sortBySecDesc(sorted, mc.sec)
				neighbours = sorted
			}
			for _, nb := range neighbours {
				if visited[nb] {
					continue
				}
				if highsecOnly && mc.sec[nb] < 0.45 {
					continue
				}
				if nb != toSystemID && o.Avoid[nb] {
					continue
				}
				visited[nb] = true
				parents[nb] = cur
				queue.PushBack(nb)
			}
		}
		return nil
	}

	if preferHighSec {
		path := bfs(true)
		if path != nil {
			return path, true
		}
		return bfs(false), false
	}
	return bfs(false), true
}

// sortBySecDesc sorts system IDs by descending security status (stable by original order for ties).
func sortBySecDesc(ids []int, sec map[int]float64) {
	// insertion sort — small lists, preserves tie order like Python's sort(key=...)
	for i := 1; i < len(ids); i++ {
		for j := i; j > 0 && sec[ids[j]] > sec[ids[j-1]]; j-- {
			ids[j], ids[j-1] = ids[j-1], ids[j]
		}
	}
}

func derefStr(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func derefFloat(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func derefIntPtr(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

// JumpDistances is one breadth-first search from origin: jumps to every reachable system
// (origin = 0); systems without a gate route are absent. highsecOnly never enters a system
// below 0.45; avoid systems are never entered. No route passes through Zarzakh (see
// ZarzakhSystemID).
func (s *SDE) JumpDistances(origin int, highsecOnly bool, avoid map[int]bool) map[int]int {
	return s.JumpDistancesExempt(origin, highsecOnly, avoid, nil)
}

// JumpDistancesExempt is JumpDistances where an avoided system that is also in exempt
// still gets its own distance but is never expanded through: no route passes through it.
func (s *SDE) JumpDistancesExempt(origin int, highsecOnly bool, avoid, exempt map[int]bool) map[int]int {
	return s.JumpDistancesZarzakh(origin, highsecOnly, avoid, exempt, false)
}

// JumpDistancesZarzakh is JumpDistancesExempt where allowZarzakh lets routes pass through
// Zarzakh (see ZarzakhSystemID).
func (s *SDE) JumpDistancesZarzakh(origin int, highsecOnly bool, avoid, exempt map[int]bool, allowZarzakh bool) map[int]int {
	dist := map[int]int{origin: 0}
	if !s.HasTable("mapSolarSystemJumps") {
		return dist
	}
	mc := s.ensureMapCaches()
	queue := []int{origin}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if gateLocked(cur, origin, allowZarzakh) {
			continue
		}
		for _, nb := range mc.adj[cur] {
			if _, seen := dist[nb]; seen {
				continue
			}
			if highsecOnly && mc.sec[nb] < 0.45 {
				continue
			}
			if avoid[nb] {
				if exempt[nb] {
					dist[nb] = dist[cur] + 1
				}
				continue
			}
			dist[nb] = dist[cur] + 1
			queue = append(queue, nb)
		}
	}
	return dist
}

// ResolveSystemNames maps names to systems case-insensitively, keeping input order:
// ids[i] has canonical name names[i]; duplicates (same system) collapse to the first;
// unresolved keeps the input spelling (trimmed), each once.
func (s *SDE) ResolveSystemNames(in []string) (ids []int, names []string, unresolved []string) {
	ids, names, unresolved = []int{}, []string{}, []string{}
	var trimmed []string
	for _, n := range in {
		if n = strings.TrimSpace(n); n != "" {
			trimmed = append(trimmed, n)
		}
	}
	if len(trimmed) == 0 {
		return ids, names, unresolved
	}
	if s.db == nil || !s.HasTable("mapSolarSystems") {
		seen := map[string]bool{}
		for _, n := range trimmed {
			if k := strings.ToLower(n); !seen[k] {
				seen[k] = true
				unresolved = append(unresolved, n)
			}
		}
		return ids, names, unresolved
	}
	args := make([]any, len(trimmed))
	for i, n := range trimmed {
		args[i] = n
	}
	rows, err := s.db.Query(
		"SELECT solarSystemID, solarSystemName FROM mapSolarSystems WHERE solarSystemName COLLATE NOCASE IN (?"+
			strings.Repeat(",?", len(trimmed)-1)+")", args...)
	canon := map[string]int{}
	canonName := map[string]string{}
	if err != nil {
		slog.Warn("sde: system-name lookup failed", "err", err)
	} else {
		for rows.Next() {
			var id int
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				slog.Warn("sde: system-name scan failed", "err", err)
				continue
			}
			canon[strings.ToLower(name)] = id
			canonName[strings.ToLower(name)] = name
		}
		if err := rows.Err(); err != nil {
			slog.Warn("sde: system-name rows failed", "err", err)
		}
		rows.Close()
	}
	seenID := map[int]bool{}
	seenBad := map[string]bool{}
	for _, n := range trimmed {
		key := strings.ToLower(n)
		if id, ok := canon[key]; ok {
			if !seenID[id] {
				seenID[id] = true
				ids = append(ids, id)
				names = append(names, canonName[key])
			}
			continue
		}
		if !seenBad[key] {
			seenBad[key] = true
			unresolved = append(unresolved, n)
		}
	}
	return ids, names, unresolved
}

// SystemSecurity is the security status of a system from the map cache.
func (s *SDE) SystemSecurity(id int) (float64, bool) {
	sec, ok := s.ensureMapCaches().sec[id]
	return sec, ok
}
