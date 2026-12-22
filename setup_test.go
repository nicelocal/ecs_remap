package ecs

import (
	"context"
	"net/netip"
	"testing"

	"github.com/coredns/caddy"
	"github.com/coredns/coredns/core/dnsserver"
	"github.com/coredns/coredns/plugin"
	"github.com/coredns/coredns/plugin/pkg/dnstest"
	"github.com/coredns/coredns/plugin/test"

	"github.com/miekg/dns"
)

func newEcs(input string) (*Ecs, error) {
	c := caddy.NewTestController("dns", input)
	if err := setup(c); err != nil {
		return nil, err
	}
	plugins := dnsserver.GetConfig(c).Plugin
	return plugins[len(plugins)-1](nil).(*Ecs), nil
}

func TestSetup(t *testing.T) {
	e, err := newEcs("ecs_remap {\n192.168.1.2 1.2.3.4/24\n\nff::1 4.3.2.0/24\n192.168.69.4 2001:db8::/32\n}")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]struct {
		ip     string
		family uint16
		mask   uint8
	}{
		"192.168.1.2":  {"1.2.3.0", 1, 24},
		"ff::1":        {"4.3.2.0", 1, 24},
		"192.168.69.4": {"2001:db8::", 2, 32},
	}
	if len(e.lookup) != len(want) {
		t.Errorf("got %d entries, want %d", len(e.lookup), len(want))
	}
	for src, w := range want {
		got := e.lookup[netip.MustParseAddr(src)]
		if got.ip.String() != w.ip || got.family != w.family || got.mask != w.mask {
			t.Errorf("%s: got %v, want %v", src, got, w)
		}
	}
}

func TestSetupErrors(t *testing.T) {
	for _, input := range []string{
		"ecs_remap",
		"ecs_remap {\n192.168.1.2\n}",
		"ecs_remap {\na 1.2.3.0/24\n}",
		"ecs_remap {\n192.168.1.2 1.2.3.0\n}",
		"ecs_remap {\n192.168.1.2 1.2.3.0/33\n}",
		"ecs_remap {\n192.168.1.2 1.2.3.0/24",
	} {
		if _, err := newEcs(input); err == nil {
			t.Errorf("%q: expected an error", input)
		}
	}
}

// The families of the address of the client and of its network may differ.
func TestFamilies(t *testing.T) {
	e, err := newEcs("ecs_remap {\n192.168.1.2 2001:db8::/32\nff::1 4.3.2.0/24\n}")
	if err != nil {
		t.Fatal(err)
	}
	for remote, want := range map[string]string{
		"192.168.1.2": "[2001:db8::]/32/0",
		"ff::1":       "4.3.2.0/24/0",
		"192.168.1.3": "",
	} {
		for _, tcp := range []bool{false, true} {
			got := ""
			e.Next = plugin.HandlerFunc(func(_ context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
				got = subnet(r)
				if _, err := r.Pack(); err != nil {
					t.Errorf("%s: invalid query: %v", remote, err)
				}
				m := new(dns.Msg)
				m.SetReply(r)
				return dns.RcodeSuccess, w.WriteMsg(m)
			})
			r := new(dns.Msg)
			r.SetQuestion("example.org.", dns.TypeA)
			rec := dnstest.NewRecorder(&test.ResponseWriter{RemoteIP: remote, TCP: tcp})
			if _, err := e.ServeDNS(context.TODO(), rec, r); err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("%s (TCP: %t): upstream got ECS %q, want %q", remote, tcp, got, want)
			}
		}
	}
}
