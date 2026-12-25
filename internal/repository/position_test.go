package repository

import "testing"

func TestPositionAt(t *testing.T) {
	tests := []struct {
		name   string
		sorted []float64
		index  int
		want   float64
		wantOK bool
	}{
		{"empty list", nil, 0, 1000, true},
		{"at start", []float64{1000, 2000}, 0, 0, true},
		{"at end", []float64{1000, 2000}, 2, 3000, true},
		{"index past end is clamped", []float64{1000}, 9, 2000, true},
		{"negative index is clamped", []float64{1000}, -3, 0, true},
		{"between two", []float64{1000, 2000}, 1, 1500, true},
		{"gap too small", []float64{1, 1 + 1e-9}, 1, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := positionAt(tt.sorted, tt.index)
			if ok != tt.wantOK || (ok && got != tt.want) {
				t.Errorf("positionAt(%v, %d) = %v, %v; want %v, %v", tt.sorted, tt.index, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestRepeatedInsertsStaySorted(t *testing.T) {
	// Always insert at index 1: the gap there halves every time, so the
	// helper must eventually ask for a renumber. Order must stay correct.
	positions := []float64{1000, 2000}
	renumbers := 0
	for i := 0; i < 500; i++ {
		pos, ok := positionAt(positions, 1)
		if !ok {
			positions = renumbered(len(positions))
			renumbers++
			pos, _ = positionAt(positions, 1)
		}
		positions = append(positions[:1], append([]float64{pos}, positions[1:]...)...)
	}
	for i := 1; i < len(positions); i++ {
		if positions[i] <= positions[i-1] {
			t.Fatalf("positions not strictly ascending at %d: %v <= %v", i, positions[i], positions[i-1])
		}
	}
	if renumbers == 0 {
		t.Error("expected at least one renumber")
	}
}
