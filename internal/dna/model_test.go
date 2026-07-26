package dna

import "testing"

func TestGraphCompactEdge_ZeroValue(t *testing.T) {
	var e GraphCompactEdge
	if e.Symbol != "" || e.FilePath != "" || e.DepType != "" || e.Level != 0 {
		t.Error("GraphCompactEdge zero value must have empty strings and zero Level")
	}
}
