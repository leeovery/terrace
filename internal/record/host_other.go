//go:build !linux && !darwin

package record

// bootID is empty: the system gives no id of its boot that this reads.
func bootID() string { return "" }
