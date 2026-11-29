package api

import (
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"testing"
)

// TestOpenAPIMatchesRoutes fails when a registered route is missing from the
// OpenAPI description or the description names a route that is not registered.
func TestOpenAPIMatchesRoutes(t *testing.T) {
	s := NewServer(Config{}, nil, nil, slog.New(slog.DiscardHandler))
	s.RegisterRead()
	s.RegisterGlobal()
	s.RegisterReservations()
	s.RegisterSubnets()
	s.RegisterOptionDefs()
	s.RegisterKeysZones()
	s.RegisterComments()
	s.RegisterBatch()
	s.RegisterOpenAPI()

	var doc struct {
		OpenAPI string                                `json:"openapi"`
		Paths   map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(openAPISpec, &doc); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(doc.OpenAPI, "3.1") {
		t.Fatalf("openapi = %q", doc.OpenAPI)
	}
	var spec []string
	for p, ops := range doc.Paths {
		for m := range ops {
			spec = append(spec, strings.ToUpper(m)+" "+p)
		}
	}
	routes := s.Routes()
	for _, r := range routes {
		if !slices.Contains(spec, r) {
			t.Errorf("route %q missing from the spec", r)
		}
	}
	for _, r := range spec {
		if !slices.Contains(routes, r) {
			t.Errorf("spec names unregistered route %q", r)
		}
	}
}
