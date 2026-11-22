//go:build race

package hook_test

// slowdown is how much slower the race detector runs a read.
const slowdown = 10
