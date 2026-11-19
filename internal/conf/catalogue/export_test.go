package catalogue

// SetTestTable swaps the registry for the given entries and returns a restore func.
func SetTestTable(es ...*Entry) (restore func()) {
	old := registry
	registry = map[regKey]*Entry{}
	for _, e := range es {
		register(e)
	}
	return func() { registry = old }
}
