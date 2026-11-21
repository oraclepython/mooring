package api

import (
	_ "embed"
	"net/http"
)

// openAPISpec is the hand-written OpenAPI 3.1 description of the API.
//
//go:embed openapi.json
var openAPISpec []byte

// RegisterOpenAPI registers GET /v1/openapi.json, which serves the embedded
// OpenAPI 3.1 description (behind authentication like the other routes).
func (s *Server) RegisterOpenAPI() {
	s.HandleFunc("GET /v1/openapi.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(openAPISpec)
	})
}
