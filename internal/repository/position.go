package repository

// Cards and lists are ordered by a floating-point "position". Moving an item
// between two others gives it the midpoint of their positions, so only the
// moved row is updated (no need to renumber every sibling on every move).

const positionStep = 1000.0

// minGap is the smallest gap we allow between neighbours before renumbering.
const minGap = 1e-6

// positionAt returns the position for inserting an item at `index` among
// siblings whose positions are `sorted` (ascending). ok is false when the
// neighbours are too close together: renumber the siblings and call again.
func positionAt(sorted []float64, index int) (pos float64, ok bool) {
	if index < 0 {
		index = 0
	}
	if index > len(sorted) {
		index = len(sorted)
	}

	switch {
	case len(sorted) == 0:
		return positionStep, true
	case index == 0:
		return sorted[0] - positionStep, true
	case index == len(sorted):
		return sorted[len(sorted)-1] + positionStep, true
	default:
		prev, next := sorted[index-1], sorted[index]
		if next-prev < minGap {
			return 0, false
		}
		return (prev + next) / 2, true
	}
}

// renumbered returns evenly spaced positions for n items.
func renumbered(n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = float64(i+1) * positionStep
	}
	return out
}
