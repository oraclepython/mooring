package api

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
)

// exportList is one list that GET /v1/<path>/export can write out.
type exportList struct {
	path    string
	key     string // the JSON key of the list answer
	conf    bool   // whether format=conf is offered
	handler func(http.ResponseWriter, *http.Request)
}

// RegisterExport registers the export routes of the list pages (design G12):
// the applied filter selection as CSV and, for the lists that have a
// dhcpd.conf form, as the blocks Mooring would write, secrets masked.
func (s *Server) RegisterExport() {
	for _, l := range []exportList{
		{"reservations", "reservations", true, s.handleHostList},
		{"subnets", "subnets", true, s.handleSubnetList},
		{"pools", "pools", true, s.handlePoolList},
		{"shared-networks", "shared_networks", true, s.handleSharedNetList},
		{"leases", "leases", false, s.handleLeasesList},
		{"classes", "classes", true, s.handleClassList},
		{"groups", "groups", true, s.handleGroupList},
		{"keys", "keys", true, s.handleKeyList},
		{"zones", "zones", true, s.handleZoneList},
		{"failover-peers", "failover_peers", true, s.handlePeerList},
		{"option-definitions", "option_definitions", false, s.handleDefList},
	} {
		s.HandleFunc("GET /v1/"+l.path+"/export", s.handleListExport(l))
	}
}

func (s *Server) handleListExport(list exportList) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		format := r.URL.Query().Get("format")
		if format != "csv" && format != "conf" {
			s.fail(w, r, badRequest("format", "invalid_value", "format must be csv or conf"))
			return
		}
		if format == "conf" && !list.conf {
			s.fail(w, r, badRequest("format", "invalid_value", list.path+" export as csv only"))
			return
		}
		ir := r.Clone(r.Context())
		q := r.URL.Query()
		q.Del("format")
		q.Del("limit")
		q.Del("offset")
		ir.URL.RawQuery = q.Encode()
		cw := newCaptureWriter()
		list.handler(cw, ir)
		if cw.status != http.StatusOK {
			for k, v := range cw.hdr {
				w.Header()[k] = v
			}
			w.WriteHeader(cw.status)
			_, _ = w.Write(cw.body.Bytes())
			return
		}
		dec := json.NewDecoder(&cw.body)
		dec.UseNumber()
		var doc map[string]any
		if err := dec.Decode(&doc); err != nil {
			s.fail(w, r, err)
			return
		}
		rawItems, _ := doc[list.key].([]any)
		items := make([]map[string]any, 0, len(rawItems))
		for _, it := range rawItems {
			if m, ok := it.(map[string]any); ok {
				items = append(items, m)
			}
		}
		qv := ir.URL.Query()
		qv.Del("view")
		filter := qv.Encode()
		if filter == "" {
			filter = "none"
		}
		stamp := s.clock().UTC()
		name := "mooring-" + list.path + "-" + stamp.Format("20060102T150405Z") + "." + format

		var body []byte
		ctype := "text/csv; charset=utf-8"
		if format == "csv" {
			var err error
			if body, err = exportCSV(items); err != nil {
				s.fail(w, r, err)
				return
			}
		} else {
			ctype = "text/plain; charset=utf-8"
			id, _, err := s.readID(r)
			if err != nil {
				s.failStore(w, r, err)
				return
			}
			m, _, err := s.pipeline.Revision(r.Context(), id)
			if err != nil {
				s.failStore(w, r, err)
				return
			}
			mm, err := m.Masked()
			if err != nil {
				s.fail(w, r, err)
				return
			}
			rendered, err := render.Render(mm)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			rev := "draft"
			if r.URL.Query().Get("view") == "deployed" {
				rev = "deployed"
			}
			ids := make([]string, 0, len(items))
			for _, it := range items {
				if s, ok := it["id"].(string); ok {
					ids = append(ids, s)
				}
			}
			var out bytes.Buffer
			fmt.Fprintf(&out, "# Mooring export of %s, %s revision %s, %s\n# filter: %s\n\n", list.path, rev, id, stamp.Format("2006-01-02T15:04:05Z07:00"), filter)
			out.WriteString(strings.Join(cutBlocks(rendered, ids), "\n\n"))
			out.WriteString("\n")
			body = out.Bytes()
		}
		w.Header().Set("Content-Type", ctype)
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		w.Header().Set("Cache-Control", "no-store")
		if et := cw.hdr.Get("ETag"); et != "" {
			w.Header().Set("ETag", et)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	}
}

// isScalar reports whether v is a JSON scalar.
func isScalar(v any) bool {
	switch v.(type) {
	case nil, string, json.Number, bool:
		return true
	}
	return false
}

// csvColumn reports whether a value can be a CSV cell: a scalar or an array
// of scalars.
func csvColumn(v any) bool {
	if isScalar(v) {
		return true
	}
	a, ok := v.([]any)
	return ok && slices.IndexFunc(a, func(e any) bool { return !isScalar(e) }) < 0
}

// exportCSV writes items as RFC 4180 CSV: id first, then the other scalar
// columns by name.
func exportCSV(items []map[string]any) ([]byte, error) {
	set := map[string]bool{}
	for _, it := range items {
		for k, v := range it {
			if csvColumn(v) && k != "last_change" {
				set[k] = true
			}
		}
	}
	// A key that holds an object or a nested array in any item is no column.
	for _, it := range items {
		for k, v := range it {
			if !csvColumn(v) {
				delete(set, k)
			}
		}
	}
	var cols []string
	for k := range set {
		if k != "id" {
			cols = append(cols, k)
		}
	}
	slices.Sort(cols)
	if set["id"] {
		cols = append([]string{"id"}, cols...)
	}
	var buf bytes.Buffer
	if len(cols) == 0 {
		return nil, nil
	}
	cw := csv.NewWriter(&buf)
	cw.UseCRLF = true
	_ = cw.Write(cols)
	for _, it := range items {
		row := make([]string, len(cols))
		for i, c := range cols {
			if v, ok := it[c]; ok && csvColumn(v) {
				row[i] = csvCell(v)
			}
		}
		_ = cw.Write(row)
	}
	cw.Flush()
	return buf.Bytes(), cw.Error()
}

// csvCell is the text of one cell; text that a spreadsheet would read as a
// formula gets a leading quote.
func csvCell(v any) string {
	var s string
	switch x := v.(type) {
	case nil:
		return ""
	case bool:
		return fmt.Sprint(x)
	case json.Number:
		return x.String()
	case string:
		s = x
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			switch y := e.(type) {
			case nil:
			case bool:
				parts[i] = fmt.Sprint(y)
			case json.Number:
				parts[i] = y.String()
			case string:
				parts[i] = y
			}
		}
		s = strings.Join(parts, "; ")
	}
	if s != "" && strings.ContainsRune("=+-@", rune(s[0])) {
		return "'" + s
	}
	return s
}

// cutBlocks returns the blocks of a rendered config that carry the ids'
// marker lines, in file order, de-indented, with the comments directly above
// their header. A block inside another selected block is dropped.
func cutBlocks(rendered []byte, ids []string) []string {
	lines := strings.Split(string(rendered), "\n")
	tabs := func(l string) int { return len(l) - len(strings.TrimLeft(l, "\t")) }
	type span struct{ h, e int }
	var spans []span
	for _, id := range ids {
		marker := model.MarkerLine(id)
		k := slices.IndexFunc(lines, func(l string) bool { return strings.TrimSpace(l) == marker })
		if k < 1 {
			continue
		}
		ind := tabs(lines[k-1])
		h := -1
		for i := k - 2; i >= 0; i-- {
			if tabs(lines[i]) == ind && !strings.HasPrefix(lines[i][ind:], "#") {
				h = i
				break
			}
		}
		if h < 0 {
			continue
		}
		for h > 0 && tabs(lines[h-1]) == ind && strings.HasPrefix(lines[h-1][ind:], "#") && !isMarkerLine(lines[h-1]) {
			h--
		}
		closer := strings.Repeat("\t", ind) + "}"
		e := -1
		for i := k + 1; i < len(lines); i++ {
			if lines[i] == closer {
				e = i
				break
			}
		}
		if e < 0 {
			continue
		}
		spans = append(spans, span{h, e})
	}
	slices.SortFunc(spans, func(a, b span) int { return a.h - b.h })
	var out []string
	last := -1
	for _, sp := range spans {
		if sp.e <= last {
			continue
		}
		ind := tabs(lines[sp.h+indexNonComment(lines[sp.h:sp.e], tabs)])
		blk := make([]string, 0, sp.e-sp.h+1)
		for _, l := range lines[sp.h : sp.e+1] {
			blk = append(blk, strings.TrimPrefix(l, strings.Repeat("\t", ind)))
		}
		out = append(out, strings.Join(blk, "\n"))
		last = sp.e
	}
	return out
}

// indexNonComment is the index of the first line of ls that is not a comment
// after its tabs: the header line.
func indexNonComment(ls []string, tabs func(string) int) int {
	for i, l := range ls {
		if !strings.HasPrefix(l[tabs(l):], "#") {
			return i
		}
	}
	return 0
}

// isMarkerLine reports whether l is a mooring-id marker comment.
func isMarkerLine(l string) bool {
	_, ok := model.MarkerID(strings.TrimSpace(l))
	return ok
}
