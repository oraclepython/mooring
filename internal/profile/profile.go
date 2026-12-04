// Package profile is the registry of compiled-in site profiles: a profile
// adds its own semantic checks, effects and routes on top of the generic
// core (architecture §5.7). The core never names a site; MOORING_PROFILE
// selects the profile by name. The package imports neither draft nor api.
package profile

import (
	"fmt"
	"sync"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// Profile is a compiled-in site profile (architecture §5.7).
type Profile interface {
	Name() string
	// Check returns the profile's findings on m (errors and warnings).
	Check(m *model.Model) ([]model.SemanticFinding, error)
	// Effects lists what the change from base to head does, in the
	// profile's own terms.
	Effects(base, head *model.Model) []Effect
	Writes() []Write
	Reads() []Read
}

// Effect is one profile effect; Kind is "changed", "added" or "removed".
// ID is the id of the entity (a subnet) the effect is about, "" when it is
// in neither model.
type Effect struct{ Subject, Key, Old, New, Kind, ID string }

// Target is what a write touches, for the batch refusal rules.
type Target struct {
	Entity        string
	Adds, Removes []string
}

// Write is one profile write endpoint; it is also a batch operation.
type Write struct {
	Method, Pattern string // Pattern is a ServeMux pattern starting "/v1/profile/"
	Status          int    // 0 means 200
	// Plan builds the edit from the path values (in pattern order) and the
	// body. A validation error is a validate.Errors.
	Plan func(pv []string, body []byte) (edit func(*model.Model) error, summary string, t Target, err error)
	// View is the single route's answer resource.
	View func(pv []string, m *model.Model) (map[string]any, error)
}

// Read is one profile read endpoint.
type Read struct {
	Pattern string // ServeMux pattern starting "/v1/profile/"
	// View answers from the draft head; status is 200 or 404.
	View func(pv []string, m *model.Model) (body map[string]any, status int, err error)
}

var (
	mu       sync.Mutex
	registry = map[string]Profile{}
)

// Register adds p under its name; it panics on a duplicate name.
func Register(p Profile) {
	mu.Lock()
	defer mu.Unlock()
	if _, dup := registry[p.Name()]; dup {
		panic(fmt.Sprintf("profile: %q registered twice", p.Name()))
	}
	registry[p.Name()] = p
}

// Lookup returns the registered profile named name.
func Lookup(name string) (Profile, bool) {
	mu.Lock()
	defer mu.Unlock()
	p, ok := registry[name]
	return p, ok
}
