//go:build !race

package listview_test

// slowdown is how much slower the race detector runs a layout: here it
// is off.
const slowdown = 1
