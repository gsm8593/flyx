package handler

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Private NONPRODUCTION documentation-address fixture. Real routing prefixes are
// checked independently by TestProductionBackbonePrefixMatches below.
func withDocumentationBackbones(t *testing.T) {
	t.Helper()
	old := routeBackbones
	routeBackbones = []struct{ prefix, net string }{
		{"192.0.2.1", "CN2"}, {"198.51.100.1", "163"},
		{"203.0.113.1", "4837"}, {"203.0.113.4", "9929"},
		{"203.0.113.7", "CMI"},
	}
	t.Cleanup(func() { routeBackbones = old })
}

func TestProductionBackbonePrefixMatches(t *testing.T) {
	want := []struct{ prefix, net string }{
		{"59.43.", "CN2"}, {"202.97.", "163"}, {"219.158.", "4837"},
		{"218.105.", "9929"}, {"210.51.", "9929"},
		{"223.118.", "CMI"}, {"223.119.", "CMI"},
		{"223.120.", "CMI"}, {"223.121.", "CMI"},
	}
	if len(routeBackbones) != len(want) {
		t.Fatalf("backbone prefix count: got %d want %d", len(routeBackbones), len(want))
	}
	for i, b := range want {
		if routeBackbones[i] != b {
			t.Errorf("backbone mapping %d: got %v want %v", i, routeBackbones[i], b)
		}
		if got := routeHopNet(b.prefix + "0.0"); got != b.net {
			t.Errorf("backbone prefix classification: got %q want %q", got, b.net)
		}
	}
	if routeHopNet("192.0.2.254") != "" {
		t.Fatal("documentation address matched real backbone")
	}
}

func hopsOf(ips ...string) []routeHop {
	hops := make([]routeHop, len(ips))
	for i, ip := range ips {
		hops[i] = routeHop{TTL: i + 1, IP: ip, Net: routeHopNet(ip)}
	}
	return hops
}

func TestClassifyRoute(t *testing.T) {
	withDocumentationBackbones(t)
	for want, ips := range map[string][]string{
		"电信 CN2 GIA": {"10.0.0.1", "192.0.2.13", "192.0.2.14", "192.0.2.132"},
		"电信 CN2 GT":  {"198.51.100.12", "192.0.2.12", "192.0.2.131"},
		"电信 163":     {"10.0.0.1", "", "198.51.100.14", "198.51.100.13"},
		"联通 9929":    {"203.0.113.42", "203.0.113.41"},
		"联通 4837":    {"203.0.113.11", "203.0.113.12"},
		"移动 CMI":     {"203.0.113.72", "192.0.2.233"},
		"未识别":        {"10.0.0.1", "", ""},
	} {
		if got := classifyRoute(hopsOf(ips...)); got != want {
			t.Errorf("%v: got %q, want %q", ips, got, want)
		}
	}
}

func TestTraceNodeRoutes(t *testing.T) {
	withDocumentationBackbones(t)
	h, r := setupLatencyHandler(t, `[
		{"name":"电信","host":"ct.example.com","port":80,"enabled":true},
		{"name":"联通","host":"cu.example.com","port":80,"enabled":true}]`)
	node := mustCreateLatencyNode(t, r, "online", 1, 0)
	mustCreateLatencyNode(t, r, "offline", 0, 0)

	old := nodeTraceroute
	t.Cleanup(func() { nodeTraceroute = old })
	calls := 0
	nodeTraceroute = func(_ *Handler, _ int64, host string, _ int) (map[string]interface{}, error) {
		calls++
		if host == "cu.example.com" {
			return nil, errors.New("未知命令类型: Traceroute")
		}
		return map[string]interface{}{
			"reached": true,
			"hops": []interface{}{
				map[string]interface{}{"ttl": 1.0, "ip": "10.0.0.1", "rttMs": 0.4},
				map[string]interface{}{"ttl": 2.0},
				map[string]interface{}{"ttl": 3.0, "ip": "192.0.2.13", "rttMs": 150.2},
			},
		}, nil
	}

	results, err := h.traceNodeRoutes(context.Background(), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	// The traced point is tried again over IPv6; this fake answers over
	// IPv4 like an old agent, so there is no IPv6 leg.
	if calls != 3 || len(results) != 1 || results[node].Points[0].IPv6 != nil {
		t.Fatalf("calls=%d results=%v", calls, results)
	}
	got := results[node]
	if got.Points[0].Route != "电信 CN2 GIA" || len(got.Points[0].Hops) != 3 || got.Points[0].Hops[2].Net != "CN2" {
		t.Fatalf("telecom point = %+v", got.Points[0])
	}
	if got.Points[1].Error == "" || got.Points[1].Route != "" {
		t.Fatalf("old agent point = %+v", got.Points[1])
	}

	// Fresh traces are not repeated; force traces again.
	if _, err := h.traceNodeRoutes(context.Background(), nil, false); err != nil || calls != 3 {
		t.Fatalf("fresh trace repeated: calls=%d err=%v", calls, err)
	}
	if _, err := h.traceNodeRoutes(context.Background(), []int64{node}, true); err != nil || calls != 6 {
		t.Fatalf("forced trace: calls=%d err=%v", calls, err)
	}

	// The latency points carry the route name.
	p := h.withRoutes(node, latencyProbe([]latencyPoint{{Name: "电信", OK: true, LatencyMs: 150}}, 1))
	if p.Points[0].Route != "电信 CN2 GIA" {
		t.Fatalf("withRoutes = %+v", p.Points)
	}
}

func TestRouteFresh(t *testing.T) {
	targets := []latencyTarget{{Name: "电信", Host: "a.example.com"}}
	now := time.Now()
	r := nodeRoute{CheckedAt: now.Add(-time.Hour).UnixMilli(), Points: []routePoint{{Name: "电信", host: "a.example.com"}}, agent: "3.3.16"}
	if !routeFresh(r, targets, "3.3.16", now) {
		t.Fatal("an hour-old trace is fresh")
	}
	if routeFresh(r, []latencyTarget{{Name: "电信", Host: "b.example.com"}}, "3.3.16", now) {
		t.Fatal("an edited point must be traced again")
	}
	// An upgraded agent is traced again, even a failure from minutes ago.
	failed := r
	failed.failed = true
	if routeFresh(failed, targets, "3.3.17", now) {
		t.Fatal("a trace by an older agent must not count as fresh")
	}
	r.failed = true
	r.CheckedAt = now.Add(-7 * time.Hour).UnixMilli()
	if routeFresh(r, targets, "3.3.16", now) {
		t.Fatal("a failed trace is retried after six hours")
	}
}

func TestRefineHopNetSplitsCMIN2(t *testing.T) {
	old := hopASNLookup
	t.Cleanup(func() { hopASNLookup = old })
	var asked []string
	hopASNLookup = func(name string) ([]string, error) {
		asked = append(asked, name)
		switch name {
		case "73.113.0.203.origin.asn.cymru.com":
			return []string{"58807 | 203.0.113.0/24 | HK | apnic | 2012-08-21"}, nil
		case "74.113.0.203.origin.asn.cymru.com":
			return []string{"58453 9808 | 203.0.113.0/24 | HK | apnic | 2012-08-21"}, nil
		case "71.113.0.203.origin.asn.cymru.com":
			return nil, errors.New("timeout")
		}
		return nil, nil
	}

	if got := refineHopNet("203.0.113.73", "CMI"); got != "CMIN2" {
		t.Fatalf("AS58807 hop = %q", got)
	}
	if got := refineHopNet("203.0.113.74", "CMI"); got != "CMI" {
		t.Fatalf("AS58453 hop = %q", got)
	}
	if got := refineHopNet("203.0.113.71", "CMI"); got != "CMI" {
		t.Fatalf("failed lookup must stay CMI, got %q", got)
	}
	if got := refineHopNet("192.0.2.11", "CN2"); got != "CN2" || len(asked) != 3 {
		t.Fatalf("non-CMI hops are not looked up: %q, asked %v", got, asked)
	}
	// Answers are cached; failures are asked again.
	refineHopNet("203.0.113.73", "CMI")
	refineHopNet("203.0.113.71", "CMI")
	if len(asked) != 4 {
		t.Fatalf("asked %v", asked)
	}
	if got := classifyRoute([]routeHop{{IP: "203.0.113.73", Net: "CMIN2"}, {IP: "203.0.113.74", Net: "CMI"}}); got != "移动 CMIN2" {
		t.Fatalf("route with a CMIN2 hop = %q", got)
	}
}

func TestTraceNodeRoutesAgainAfterAgentUpgrade(t *testing.T) {
	withDocumentationBackbones(t)
	h, r := setupLatencyHandler(t, `[{"name":"电信","host":"ct.example.com","port":80,"enabled":true}]`)
	node := mustCreateLatencyNode(t, r, "online", 1, 0)
	if err := r.UpdateNodeOnline(node, 1, "3.3.15", 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	old := nodeTraceroute
	t.Cleanup(func() { nodeTraceroute = old })
	upgraded := false
	nodeTraceroute = func(*Handler, int64, string, int) (map[string]interface{}, error) {
		if !upgraded {
			return nil, errors.New("未知命令类型: Traceroute")
		}
		return map[string]interface{}{"reached": true, "hops": []interface{}{
			map[string]interface{}{"ttl": 1.0, "ip": "198.51.100.11"},
		}}, nil
	}

	got, _ := h.traceNodeRoutes(context.Background(), nil, false)
	if got[node].Points[0].Error == "" {
		t.Fatalf("old agent = %+v", got[node].Points[0])
	}
	// Same agent: the failure is not retried yet.
	if got, _ := h.traceNodeRoutes(context.Background(), nil, false); len(got) != 0 {
		t.Fatalf("retried too soon: %v", got)
	}
	// The node upgrades its agent; the next round traces it again.
	upgraded = true
	if err := r.UpdateNodeOnline(node, 1, "3.3.17", 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	got, _ = h.traceNodeRoutes(context.Background(), nil, false)
	if p := got[node].Points; len(p) != 1 || p[0].Error != "" || p[0].Route != "电信 163" {
		t.Fatalf("after upgrade = %+v", got[node])
	}
}

func TestIPv6RouteByOriginAS(t *testing.T) {
	if got := asnQueryName("2001:db8::1"); got != "1.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.8.b.d.0.1.0.0.2.origin6.asn.cymru.com" {
		t.Fatalf("IPv6 query name = %q", got)
	}
	if got := asnQueryName("203.0.113.73"); got != "73.113.0.203.origin.asn.cymru.com" {
		t.Fatalf("IPv4 query name = %q", got)
	}

	old := hopASNLookup
	t.Cleanup(func() { hopASNLookup = old })
	asns := map[string]string{
		"2001:db8::1": "4809", "2001:db8::2": "4809",
		"2001:db8::6": "4134", "2001:db8::7": "4134",
		"2001:db8::5": "9929", "2001:db8::4": "4837",
		"2001:db8::3": "58807",
	}
	byName := map[string]string{}
	for ip, asn := range asns {
		byName[asnQueryName(ip)] = asn
	}
	hopASNLookup = func(name string) ([]string, error) {
		if asn, ok := byName[name]; ok {
			return []string{asn + " | ::/32 | CN | apnic | 2010-01-01"}, nil
		}
		return nil, errors.New("not found")
	}
	hops := func(ips ...string) []routeHop {
		out := make([]routeHop, len(ips))
		for i, ip := range ips {
			out[i] = routeHop{TTL: i + 1, IP: ip, Net: hopNet(ip)}
		}
		return out
	}
	for want, ips := range map[string][]string{
		// CN2 first, provincial ChinaNet at the end: still GIA.
		"电信 CN2 GIA": {"fe80::1", "2001:db8::1", "2001:db8::2", "2001:db8::6"},
		"电信 CN2 GT":  {"2001:db8::6", "2001:db8::1", "2001:db8::7"},
		"电信 163":     {"2001:db8::7", "2001:db8::6", "2001:db8::7"},
		"联通 9929":    {"2001:db8::5", "2001:db8::4"},
		"联通 4837":    {"2001:db8::4"},
		"移动 CMIN2":   {"2001:db8::3"},
		"未识别":        {"fe80::1", "2001:db8::9"},
	} {
		if got := classifyRoute(hops(ips...)); got != want {
			t.Errorf("%v: got %q, want %q", ips, got, want)
		}
	}

	p := routePointFrom(latencyTarget{Name: "电信", Host: "ct.example.com"}, map[string]interface{}{
		"ip": "2001:db8::8", "reached": true,
		"hops": []interface{}{map[string]interface{}{"ttl": 1, "ip": "2001:db8::1"}},
	}, nil)
	if p.Family != "IPv6" || p.Route != "电信 CN2 GIA" {
		t.Fatalf("IPv6 point = %+v", p)
	}
	if e := routePointFrom(latencyTarget{Name: "电信"}, nil, errors.New("节点没有 IPv4 路由，目标没有 IPv6 地址")).Error; e != "服务器只有 IPv6，测试点没有 IPv6 地址" {
		t.Fatalf("error = %q", e)
	}
}

func TestTraceNodeRoutesDualStack(t *testing.T) {
	withDocumentationBackbones(t)
	h, r := setupLatencyHandler(t, `[{"name":"电信","host":"ct.example.com","port":80,"enabled":true}]`)
	node := mustCreateLatencyNode(t, r, "dual", 1, 0)
	old, oldLookup := nodeTraceroute, hopASNLookup
	t.Cleanup(func() { nodeTraceroute, hopASNLookup = old, oldLookup })
	hopASNLookup = func(name string) ([]string, error) {
		if name == asnQueryName("2001:db8::6") {
			return []string{"4134 | 240e::/20 | CN | apnic | 2010-01-01"}, nil
		}
		return nil, errors.New("not found")
	}
	nodeTraceroute = func(_ *Handler, _ int64, _ string, family int) (map[string]interface{}, error) {
		if family == 6 {
			return map[string]interface{}{"ip": "2001:db8::9", "reached": true,
				"hops": []interface{}{map[string]interface{}{"ttl": 1.0, "ip": "2001:db8::6"}}}, nil
		}
		return map[string]interface{}{"ip": "203.0.113.9", "reached": true,
			"hops": []interface{}{map[string]interface{}{"ttl": 1.0, "ip": "192.0.2.13"}}}, nil
	}
	results, err := h.traceNodeRoutes(context.Background(), nil, true)
	if err != nil {
		t.Fatal(err)
	}
	pt := results[node].Points[0]
	if pt.Route != "电信 CN2 GIA" || pt.IPv6 == nil || pt.IPv6.Family != "IPv6" || pt.IPv6.Route != "电信 163" {
		t.Fatalf("dual-stack point = %+v / %+v", pt, pt.IPv6)
	}
	p := h.withRoutes(node, latencyProbe([]latencyPoint{{Name: "电信", OK: true}}, 1))
	if p.Points[0].Route != "电信 CN2 GIA" || p.Points[0].RouteV6 != "电信 163" {
		t.Fatalf("withRoutes = %+v", p.Points)
	}

	// An IPv6 route change is reported on its own line.
	next := results[node]
	changed := *next.Points[0].IPv6
	changed.Route = "电信 CN2 GIA"
	next.Points = []routePoint{{Name: "电信", Route: "电信 CN2 GIA", IPv6: &changed}}
	if got := routeChanges(results[node], next); len(got) != 1 || got[0] != "电信（IPv6）：电信 163 → 电信 CN2 GIA" {
		t.Fatalf("routeChanges = %v", got)
	}
}
