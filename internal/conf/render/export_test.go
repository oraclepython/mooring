package render

// SetRenderHook installs a test-only corruption of the rendered bytes seen
// by SelfCheck and returns a function that removes it.
func SetRenderHook(h func([]byte) []byte) (restore func()) {
	old := renderHook
	renderHook = h
	return func() { renderHook = old }
}
