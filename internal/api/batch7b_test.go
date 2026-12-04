package api

import (
	"strings"
	"testing"
)

// TestBatchBlocksAndRegions (leg 7b close-out): batches that mix block
// routes with region routes.
func TestBatchBlocksAndRegions(t *testing.T) {
	const gid = "group=01a24152-7c3e-7a10-9f2b-5d8e1c0ac0ff"
	const cid = "on=01a24152-7c3e-7a10-9f2b-5d8e1c0ac0de"
	create := `[
		{"method":"POST","path":"/v1/groups","body":{"id":"` + gid + `"}},
		{"method":"POST","path":"/v1/groups/` + gid + `/blocks","body":{"kind":"define","name":"fn","params":["px"],"body":[{"text":"return px"}]}},
		{"method":"POST","path":"/v1/global/blocks","body":{"id":"` + cid + `","kind":"on","events":["commit"],"body":[{"text":"set v = fn(\"a\")"}]}}]`

	t.Run("create region and block in it", func(t *testing.T) {
		f, tag := blockFixture(t)
		code, m, body := f.batch(t, tag, create)
		if code != 200 || len(m["results"].([]any)) != 3 {
			t.Fatalf("create: %d %s", code, body)
		}
		out := f.export(t)
		for _, want := range []string{"define fn(px)", "return px;", `set v = fn("a")`} {
			if !hasText(out, want) {
				t.Errorf("%q not exported:\n%s", want, out)
			}
		}
		if g := f.getJSON(t, "/v1/groups/"+gid); g["id"] != gid {
			t.Errorf("group %v", g)
		}
	})

	t.Run("delete order", func(t *testing.T) {
		f, tag := blockFixture(t)
		code, m, body := f.batch(t, tag, create)
		if code != 200 {
			t.Fatalf("create: %d %s", code, body)
		}
		tag = m["etag"].(string)
		code, m, _ = f.batch(t, tag, `[
			{"method":"DELETE","path":"/v1/groups/`+gid+`"},
			{"method":"DELETE","path":"/v1/blocks/`+cid+`"}]`)
		if codes := strings.Join(errPaths(m), ","); code != 409 || !strings.Contains(codes, "operations[0]") || !strings.Contains(codes, "called") {
			t.Errorf("group first: %d %v", code, errPaths(m))
		}
		f.unchanged(t, tag)
		code, _, body = f.batch(t, tag, `[
			{"method":"DELETE","path":"/v1/blocks/`+cid+`"},
			{"method":"DELETE","path":"/v1/groups/`+gid+`"}]`)
		if code != 200 {
			t.Fatalf("caller first: %d %s", code, body)
		}
		if out := f.export(t); hasText(out, "define fn") || hasText(out, "set v") {
			t.Errorf("still exported:\n%s", out)
		}
	})

	t.Run("switch in a subnet", func(t *testing.T) {
		f, tag := blockFixture(t)
		const sid = "switch=01a24152-7c3e-7a10-9f2b-5d8e1c0afeed"
		// Creating a block and editing it in one batch is set_twice by
		// design, so the switch is created in the first batch and its
		// expr changed in the second, beside a region create.
		code, m, body := f.batch(t, tag, `[
			{"method":"POST","path":"/v1/subnets","body":{"id":"subnet=01a24152-7c3e-7a10-9f2b-5d8e1c0a5b07","network":"10.7.0.0/24"}},
			{"method":"POST","path":"/v1/subnets/subnet=01a24152-7c3e-7a10-9f2b-5d8e1c0a5b07/blocks","body":{"id":"`+sid+`","kind":"switch","expr":{"option":"host-name"},"cases":[{"value":{"hex":"ff:61"},"body":[{"text":"break"}]}]}}]`)
		if code != 200 {
			t.Fatalf("create: %d %s", code, body)
		}
		tag = m["etag"].(string)
		code, m, _ = f.batch(t, tag, `[
			{"method":"POST","path":"/v1/groups","body":{"id":"group=01a24152-7c3e-7a10-9f2b-5d8e1c0aabcd"}},
			{"method":"PATCH","path":"/v1/blocks/`+sid+`","body":{"expr":{"text":"extract-int (option host-name, 8)"}}}]`)
		if got := strings.Join(errPaths(m), ","); code != 422 || !strings.Contains(got, "operations[1]") || !strings.Contains(got, "cases[0].value case_type") {
			t.Errorf("switch: %d %v", code, errPaths(m))
		}
		f.unchanged(t, tag)
	})

	t.Run("stale If-Match", func(t *testing.T) {
		f, tag := blockFixture(t)
		if code, _, body := f.batch(t, tag, `[{"method":"POST","path":"/v1/global/blocks","body":{"kind":"if","expr":{"call":"known"}}}]`); code != 200 {
			t.Fatalf("first: %d %s", code, body)
		}
		now := f.etagNow(t)
		code, _, _ := f.batch(t, tag, create)
		if code != 412 {
			t.Errorf("stale: %d, want 412", code)
		}
		f.unchanged(t, now)
	})
}
