//go:build !race

package listview

// raced is whether the race detector is on: here it is off, and the tree
// sweep sweeps every width.
const raced = false
