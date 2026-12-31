//go:build !darwin

package desktop

// Main runs f. On macOS there is more to it.
func Main(f func() error) error { return f() }
