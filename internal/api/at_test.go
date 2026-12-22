package api

import (
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// atRe is a placeholder of f.at. A letter must follow "{", so JSON never
// matches.
var atRe = regexp.MustCompile(`\{([a-z][a-z-]*):([^{}]*)\}`)

// at is s with each {kind:key} replaced by the id of that entity of the draft
// head (kinds and keys as idOf takes them); it fails the test when there is
// none. {none:KIND} is a well-formed id of the kind that no entity has.
func (f *fixture) at(t *testing.T, s string) string {
	t.Helper()
	return atRe.ReplaceAllStringFunc(s, func(m string) string {
		t.Helper()
		g := atRe.FindStringSubmatch(m)
		if g[1] != "none" {
			return idOf(t, f, g[1]+":"+g[2])
		}
		k := model.Kind(g[2])
		if k == "option-definition" {
			k = model.KindOptionDef
		}
		if !slices.Contains(model.Kinds, k) {
			t.Fatalf("no kind %q", g[2])
		}
		return model.DerivedID(k, "no such")
	})
}

// translatedFiles are the test files that still have requests by name, which
// do translates into ids. The list only shrinks.
var translatedFiles = map[string]bool{
	"batch6b_test.go":        true,
	"batch_test.go":          true,
	"batchsteps_test.go":     true,
	"blocks_events_test.go":  true,
	"blocks_test.go":         true,
	"carries_test.go":        true,
	"classes_test.go":        true,
	"comments_test.go":       true,
	"deployments_test.go":    true,
	"fixwave_test.go":        true,
	"global_test.go":         true,
	"groups_test.go":         true,
	"history_record_test.go": true,
	"ids_test.go":            true,
	"keys_test.go":           true,
	"masked_test.go":         true,
	"openapi_test.go":        true,
	"optdefs_test.go":        true,
	"page_more_test.go":      true,
	"peers_test.go":          true,
	"pools_test.go":          true,
	"profile_ns10_test.go":   true,
	"reservations_test.go":   true,
	"sharednets_test.go":     true,
	"storedop_test.go":       true,
	"structured_test.go":     true,
	"subnets_test.go":        true,
	"views_test.go":          true,
}

// refuseByName panics when the outermost test file of the call is not one of
// translatedFiles.
func refuseByName() {
	pc := make([]uintptr, 64)
	frames := runtime.CallersFrames(pc[:runtime.Callers(2, pc)])
	file := ""
	for {
		fr, more := frames.Next()
		if strings.HasSuffix(fr.File, "_test.go") {
			file = filepath.Base(fr.File)
		}
		if !more {
			break
		}
	}
	if !translatedFiles[file] {
		panic(file + ": request by name; use f.at")
	}
}

const atSrc = "host a {\n\tfixed-address 192.0.2.5;\n}\n" +
	"subnet 192.0.2.0 netmask 255.255.255.0 {\n\tpool {\n\t\trange 192.0.2.100 192.0.2.120;\n\t}\n}\n" +
	"class \"c\" {\n\tmatch hardware;\n}\nclass \"d\" {\n\tmatch hardware;\n}\n" +
	"subclass \"c\" \"x\" {\n}\nsubclass \"d\" \"x\" {\n}\nsubclass \"d\" 1:2 {\n}\n" +
	"zone Z.Example. {\n\tprimary 10.0.0.1;\n}\n" +
	"option space sp;\noption sp.x code 1 = text;\n"

func TestAt(t *testing.T) {
	f, _ := subnetFixture(t, atSrc)
	var host, sub, pool, zone, space, def string
	var classes, subclasses []string
	for _, e := range model.MooringIDs(headModel(t, f)) {
		switch n := e.Item.(type) {
		case *model.Host:
			host = n.ID
		case *model.Subnet:
			sub = n.ID
		case *model.Pool:
			pool = n.ID
		case *model.Class:
			classes = append(classes, n.ID)
		case *model.Subclass:
			subclasses = append(subclasses, n.ID)
		case *model.Zone:
			zone = n.ID
		case *model.OptionSpace:
			space = n.ID
		case *model.OptionDefinition:
			def = n.ID
		}
	}
	if len(classes) != 2 || len(subclasses) != 3 {
		t.Fatalf("fixture: classes %v subclasses %v", classes, subclasses)
	}
	for in, want := range map[string]string{
		"/v1/reservations/{host:a}":                                         "/v1/reservations/" + host,
		"/v1/pools?subnet={subnet:192.0.2.0_24}":                            "/v1/pools?subnet=" + sub,
		"/v1/pools/{pool:192.0.2.0_24/192.0.2.100-192.0.2.120}":             "/v1/pools/" + pool,
		`{"class":"{class:d}","key":"{zone:z.example}"}`:                    `{"class":"` + classes[1] + `","key":"` + zone + `"}`,
		`{subclass:"x"} {subclass:d/"x"} {subclass:1:2} {subclass:d/01:02}`: subclasses[0] + " " + subclasses[1] + " " + subclasses[2] + " " + subclasses[2],
		"{option-space:sp} {option-definition:sp.x}":                        space + " " + def,
		"{none:host} {none:option-definition}":                              model.DerivedID(model.KindHost, "no such") + " " + model.DerivedID(model.KindOptionDef, "no such"),
		`{"a":{"b":1},"c":[{}],"anchor": "x:y"}`:                            `{"a":{"b":1},"c":[{}],"anchor": "x:y"}`,
		"option:{host:a}/routers":                                           "option:" + host + "/routers",
	} {
		if got := f.at(t, in); got != want {
			t.Errorf("at(%s) = %s, want %s", in, got, want)
		}
	}
	if id := f.at(t, "{none:subnet}"); strings.ContainsAny(id, "{}") || id == sub {
		t.Errorf("none:subnet = %s", id)
	}
}
