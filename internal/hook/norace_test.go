//go:build !race

package hook_test

// slowdown is how much slower the race detector runs a read: here it is
// off.
const slowdown = 1
