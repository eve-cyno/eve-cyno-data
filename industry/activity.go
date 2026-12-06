package industry

// ActivityFromESI maps an ESI industry activity id to the engine's activity id.
// ESI reports reactions as 9; 11 is accepted too (the live ESI value is
// UNVERIFIED). The engine uses 11 for reactions. Every other known ESI id (1 manufacturing, 3 TE research, 4 ME
// research, 5 copying, 7 reverse engineering, 8 invention) maps to itself. An
// unknown id gives ok = false.
func ActivityFromESI(id int32) (int8, bool) {
	switch id {
	case 9, 11:
		return 11, true
	case 1, 3, 4, 5, 7, 8:
		return int8(id), true
	}
	return 0, false
}
