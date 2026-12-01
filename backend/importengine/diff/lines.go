package diff

import "strings"

type LineKind string

const (
	Same LineKind = "same"
	Add  LineKind = "add"
	Del  LineKind = "del"
)

type Line struct {
	Kind LineKind `json:"kind"`
	Text string   `json:"text"`
}

// Past this many line pairs the longest-common-subsequence table gets too
// big to build, so the texts are shown as replaced wholesale.
const maxLinePairs = 1_000_000

// Lines is the line diff of two texts.
func Lines(before, after string) []Line {
	a, b := strings.Split(before, "\n"), strings.Split(after, "\n")
	if len(a)*len(b) > maxLinePairs {
		out := make([]Line, 0, len(a)+len(b))
		for _, t := range a {
			out = append(out, Line{Del, t})
		}
		for _, t := range b {
			out = append(out, Line{Add, t})
		}
		return out
	}

	// lcs[i][j] is the common length of a[i:] and b[j:].
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}

	out := make([]Line, 0, len(a)+len(b))
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			out = append(out, Line{Same, a[i]})
			i++
			j++
		case lcs[i+1][j] >= lcs[i][j+1]:
			out = append(out, Line{Del, a[i]})
			i++
		default:
			out = append(out, Line{Add, b[j]})
			j++
		}
	}
	for ; i < len(a); i++ {
		out = append(out, Line{Del, a[i]})
	}
	for ; j < len(b); j++ {
		out = append(out, Line{Add, b[j]})
	}
	return out
}
