//go:build race

package listview

// raced is whether the race detector is on, which runs the tree sweep
// some ten times slower: it sweeps a sample of the widths.
const raced = true
