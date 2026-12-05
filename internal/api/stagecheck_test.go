package api

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

const stageSrc = "subnet 192.168.40.0 netmask 255.255.255.0 {\n\tpool {\n\t\trange 192.168.40.151 192.168.40.253;\n\t}\n}\n" +
	"subnet 10.0.0.0 netmask 255.255.254.0 {\n}\n"

func stageModel(t *testing.T) (m *model.Model, sub24, sub23, pool string) {
	t.Helper()
	m, _, err := model.FromFile(stageSrc)
	if err != nil {
		t.Fatal(err)
	}
	for _, sa := range findSubnets(m) {
		switch sa.subnet.Network.String() {
		case "192.168.40.0":
			sub24 = sa.subnet.ID
			for _, x := range sa.subnet.Body {
				if p, ok := x.(*model.Pool); ok {
					pool = p.ID
				}
			}
		case "10.0.0.0":
			sub23 = sa.subnet.ID
		}
	}
	if sub24 == "" || sub23 == "" || pool == "" {
		t.Fatal("ids missing")
	}
	return
}

func op(method, path, body string) batchOp {
	o := batchOp{Method: method, Path: path}
	if body != "" {
		o.Body = json.RawMessage(body)
	}
	return o
}

func TestStageRangeErrors(t *testing.T) {
	m, s24, s23, pool := stageModel(t)
	put := func(id, body string) batchOp { return op("PUT", "/v1/profile/subnets/"+url.PathEscape(id), body) }
	patch := func(id, body string) batchOp { return op("PATCH", "/v1/pools/"+id, body) }
	type want struct{ path, code, msg string }
	cases := []struct {
		name string
		op   batchOp
		want []want
	}{
		{"profile valid", put(s24, `{"static_range":"192.168.40.20-192.168.40.150"}`), nil},
		{"pool valid", patch(pool, `{"ranges":[{"low":"192.168.40.112","high":"192.168.40.253"}]}`), nil},
		{"profile network", put(s24, `{"static_range":"192.168.40.0-192.168.40.19"}`), []want{{"operations[3].static_range", "range_network_address", "192.168.40.0 is the subnet's network address"}}},
		{"pool network", patch(pool, `{"ranges":[{"low":"192.168.40.0","high":"192.168.40.19"}]}`), []want{{"operations[3].ranges[0]", "range_network_address", ""}}},
		{"profile broadcast", put(s24, `{"static_range":"192.168.40.200-192.168.40.255"}`), []want{{"operations[3].static_range", "range_broadcast_address", "192.168.40.255 is the subnet's broadcast address"}}},
		{"pool broadcast", patch(pool, `{"ranges":[{"low":"192.168.40.200","high":"192.168.40.255"}]}`), []want{{"operations[3].ranges[0]", "range_broadcast_address", ""}}},
		{"profile outside", put(s24, `{"static_range":"192.168.41.5-192.168.41.9"}`), []want{{"operations[3].static_range", "range_outside_subnet", "192.168.41.5 lies outside subnet 192.168.40.0/24"}}},
		{"pool outside", patch(pool, `{"ranges":[{"low":"192.168.41.5","high":"192.168.41.9"}]}`), []want{{"operations[3].ranges[0]", "range_outside_subnet", "192.168.41.5 lies outside subnet 192.168.40.0/24"}}},
		{"profile reversed", put(s24, `{"static_range":"192.168.40.200-192.168.40.100"}`), []want{{"operations[3].static_range", "invalid_range", "the range's last address must not be below its first"}}},
		{"pool reversed", patch(pool, `{"ranges":[{"low":"192.168.40.200","high":"192.168.40.100"}]}`), []want{{"operations[3].ranges[0]", "invalid_range", ""}}},
		{"profile unparseable", put(s24, `{"static_range":"300.1.1.1-192.168.40.5"}`), []want{{"operations[3].static_range", "invalid_range", "range must be <first>-<last> (IPv4)"}}},
		{"pool unparseable", patch(pool, `{"ranges":[{"low":"300.1.1.1","high":"192.168.40.5"}]}`), []want{{"operations[3].ranges[0]", "invalid_range", "low and high must be IPv4 addresses"}}},
		{"only reservation bad", put(s24, `{"static_range":"192.168.40.20-192.168.40.30","reservation_range":"192.168.40.0-192.168.40.9"}`), []want{{"operations[3].reservation_range", "range_network_address", ""}}},
		{"both bad, static first", put(s24, `{"reservation_range":"192.168.40.0-192.168.40.9","static_range":"192.168.40.0-192.168.40.9"}`), []want{{"operations[3].static_range", "range_network_address", ""}, {"operations[3].reservation_range", "range_network_address", ""}}},
		{"second pool range bad", patch(pool, `{"ranges":[{"low":"192.168.40.151","high":"192.168.40.200"},{"low":"192.168.41.1"}]}`), []want{{"operations[3].ranges[1]", "range_outside_subnet", ""}}},
		{"pool single valid", patch(pool, `{"ranges":[{"low":"192.168.40.160"}]}`), nil},
		{"pool single empty high valid", patch(pool, `{"ranges":[{"low":"192.168.40.160","high":""}]}`), nil},
		{"/23 valid", put(s23, `{"static_range":"10.0.1.0-10.0.1.10"}`), nil},
		{"/23 network", put(s23, `{"static_range":"10.0.0.0-10.0.1.10"}`), []want{{"operations[3].static_range", "range_network_address", ""}}},
		{"/23 broadcast", put(s23, `{"static_range":"10.0.1.10-10.0.1.255"}`), []want{{"operations[3].static_range", "range_broadcast_address", ""}}},
		{"unknown subnet", put("nope", `{"static_range":"192.168.40.0-192.168.40.9"}`), nil},
		{"unknown pool", patch("nope", `{"ranges":[{"low":"192.168.40.0"}]}`), nil},
		{"pool patch without ranges", patch(pool, `{"options": []}`), nil},
		{"pool delete", op("DELETE", "/v1/pools/"+pool, ""), nil},
		{"subnet post", op("POST", "/v1/subnets", `{"static_range":"192.168.40.0-192.168.40.9"}`), nil},
		{"malformed profile", put(s24, `{"static_range":`), nil},
		{"malformed pool", patch(pool, `{"ranges":`), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := stageRangeErrors(m, c.op, 3)
			if len(got) != len(c.want) {
				t.Fatalf("got %v, want %d errors", got, len(c.want))
			}
			for k, w := range c.want {
				if got[k].Path != w.path || got[k].Code != w.code || !strings.Contains(got[k].Message, w.msg) {
					t.Errorf("error %d: got %+v, want %+v", k, got[k], w)
				}
			}
		})
	}
}
