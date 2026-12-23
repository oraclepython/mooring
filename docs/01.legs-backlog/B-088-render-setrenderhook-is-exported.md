# B-088: `render.SetRenderHook` is exported

- **Status:** dropped (Dan, 2026-12-23: a test seam, production never calls it)
- **Area:** Client and UI
- **Timeline group:** N9
- **Source:** leg-13a §6

A test seam (corrupts rendered bytes before the self-check's re-import) moved out of `export_test.go` so `internal/draft` tests can use it; production never calls it. Consider an internal test package or build tag.
