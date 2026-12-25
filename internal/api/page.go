package api

import (
	"net/http"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Paging of the Network lists (leg 17a): the backend filters, orders and
// windows a list; the answer keeps its array and adds a page object
// {total, offset, limit}. limit is null when the request gave none.

// pageReq is the window a request asked for.
type pageReq struct {
	limit, offset int
	limited       bool
}

// parsePage reads ?limit= (1..500) and ?offset= (0 or more, default 0).
func parsePage(r *http.Request) (pageReq, error) {
	var p pageReq
	q := r.URL.Query()
	if q.Has("limit") {
		n, err := strconv.Atoi(q.Get("limit"))
		if err != nil || n < 1 || n > 500 {
			return p, badRequest("limit", "invalid_range", "limit must be 1..500")
		}
		p.limit, p.limited = n, true
	}
	offset, err := parseOffset(r)
	if err != nil {
		return p, err
	}
	p.offset = offset
	return p, nil
}

// parseOffset reads ?offset= (0 or more, default 0).
func parseOffset(r *http.Request) (int, error) {
	q := r.URL.Query()
	if !q.Has("offset") {
		return 0, nil
	}
	n, err := strconv.Atoi(q.Get("offset"))
	if err != nil || n < 0 {
		return 0, badRequest("offset", "invalid_range", "offset must be 0 or more")
	}
	return n, nil
}

// parseCursorOffset is parseOffset for a list that also has a cursor, in the
// query parameter cursor: a request gives one or the other.
func parseCursorOffset(r *http.Request, cursor string) (int, error) {
	n, err := parseOffset(r)
	if err != nil {
		return 0, err
	}
	if n > 0 && r.URL.Query().Get(cursor) != "" {
		return 0, badRequest("offset", "invalid_combination", "offset and "+cursor+" cannot be used together")
	}
	return n, nil
}

// cursorPage is the page object of a list that has a cursor too (leg 34).
func cursorPage(total int, next string, offset, limit int) map[string]any {
	return map[string]any{"total": total, "next": next, "offset": offset, "limit": limit}
}

// applyPage returns the window of list and the page object; total is the
// length of list before the window.
func applyPage[T any](list []T, p pageReq) ([]T, map[string]any) {
	total := len(list)
	start := min(p.offset, total)
	end := total
	if p.limited {
		end = min(start+p.limit, total)
	}
	out := list[start:end]
	if out == nil {
		out = []T{}
	}
	return out, pageObject(total, p)
}

// pageObject is the page object of an answer: total counts the whole list.
func pageObject(total int, p pageReq) map[string]any {
	var limit any
	if p.limited {
		limit = p.limit
	}
	return map[string]any{"total": total, "offset": p.offset, "limit": limit}
}

// matchQ is true when q is empty or any field contains it, ignoring case.
func matchQ(q string, fields ...string) bool {
	if q == "" {
		return true
	}
	q = strings.ToLower(q)
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), q) {
			return true
		}
	}
	return false
}

// ipKey parses an address, or the address part of a network such as
// 192.168.10.0/24 or 192.168.10.0_24; anything else is the zero Addr, which sorts first.
func ipKey(s string) netip.Addr {
	if i := strings.IndexAny(s, "/_"); i >= 0 {
		s = s[:i]
	}
	a, _ := netip.ParseAddr(s)
	return a
}

// strOf is the string of a view field, "" when it is not a string.
func strOf(v any) string {
	s, _ := v.(string)
	return s
}

// pageNamed applies the request's q (matched against the given fields of each
// view) and a stable order on sortField, then the window.
func pageNamed(r *http.Request, pg pageReq, list []map[string]any, sortField string, qFields ...string) ([]map[string]any, map[string]any) {
	q := r.URL.Query().Get("q")
	list = slices.DeleteFunc(list, func(v map[string]any) bool {
		fs := make([]string, len(qFields))
		for i, f := range qFields {
			fs[i] = strOf(v[f])
		}
		return !matchQ(q, fs...)
	})
	sort.SliceStable(list, func(i, j int) bool {
		return strings.Compare(strOf(list[i][sortField]), strOf(list[j][sortField])) < 0
	})
	return applyPage(list, pg)
}

// parsePageOrFail reads the page request; on error it has answered.
func (s *Server) parsePageOrFail(w http.ResponseWriter, r *http.Request) (pageReq, bool) {
	pg, err := parsePage(r)
	if err != nil {
		s.fail(w, r, err)
		return pg, false
	}
	return pg, true
}
