package ecs

import (
	"context"
	"net"
	"net/netip"
	"testing"

	"github.com/coredns/coredns/plugin"
	"github.com/coredns/coredns/plugin/pkg/dnstest"
	"github.com/coredns/coredns/plugin/test"

	"github.com/miekg/dns"
)

func subnet(m *dns.Msg) string {
	if o := m.IsEdns0(); o != nil {
		for _, s := range o.Option {
			if ecs, ok := s.(*dns.EDNS0_SUBNET); ok {
				return ecs.String()
			}
		}
	}
	return ""
}

func TestEcs(t *testing.T) {
	// test.ResponseWriter uses 10.240.0.1 as the address of the client.
	mapped := map[netip.Addr]cidr{netip.MustParseAddr("10.240.0.1"): {ip: net.IPv4(1, 2, 3, 0).To4(), family: 1, mask: 24}}

	for _, tc := range []struct {
		name         string
		lookup       map[netip.Addr]cidr
		edns         bool
		ecs          bool
		wantUpstream string
		want         string
	}{
		{"mapped, no EDNS", mapped, false, false, "1.2.3.0/24/0", ""},
		{"mapped, no ECS", mapped, true, false, "1.2.3.0/24/0", ""},
		{"mapped, ECS", mapped, true, true, "1.2.3.0/24/0", "192.0.2.0/25/25"},
		{"not mapped, no EDNS", nil, false, false, "", ""},
		{"not mapped, ECS", nil, true, true, "192.0.2.0/25/0", "192.0.2.0/25/16"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := ""
			e := &Ecs{lookup: tc.lookup, Next: plugin.HandlerFunc(func(_ context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
				upstream = subnet(r)
				m := new(dns.Msg)
				m.SetReply(r)
				if upstream != "" {
					q := *r.IsEdns0().Option[0].(*dns.EDNS0_SUBNET)
					q.SourceScope = 16
					m.SetEdns0(4096, false)
					m.IsEdns0().Option = []dns.EDNS0{&q}
				}
				return dns.RcodeSuccess, w.WriteMsg(m)
			})}

			r := new(dns.Msg)
			r.SetQuestion("example.org.", dns.TypeA)
			if tc.edns {
				r.SetEdns0(4096, false)
			}
			if tc.ecs {
				r.IsEdns0().Option = []dns.EDNS0{&dns.EDNS0_SUBNET{
					Code: dns.EDNS0SUBNET, Family: 1, SourceNetmask: 25, Address: net.IPv4(192, 0, 2, 0).To4(),
				}}
			}
			query := r.String()

			rec := dnstest.NewRecorder(&test.ResponseWriter{})
			if _, err := e.ServeDNS(context.TODO(), rec, r); err != nil {
				t.Fatal(err)
			}
			if upstream != tc.wantUpstream {
				t.Errorf("upstream got ECS %q, want %q", upstream, tc.wantUpstream)
			}
			if got := subnet(rec.Msg); got != tc.want {
				t.Errorf("client got ECS %q, want %q", got, tc.want)
			}
			if !tc.edns && rec.Msg.IsEdns0() != nil {
				t.Error("client got an unexpected OPT record")
			}
			if r.String() != query {
				t.Errorf("query of the client was modified: %v", r)
			}
		})
	}
}
