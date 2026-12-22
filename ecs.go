// Package example is a CoreDNS plugin that prints "example" to stdout on every packet received.
//
// It serves as an example CoreDNS plugin with numerous code comments.
package ecs

import (
	"context"
	"net"
	"net/netip"

	"github.com/coredns/coredns/plugin"
	clog "github.com/coredns/coredns/plugin/pkg/log"

	"github.com/miekg/dns"
)

// Define log to be a logger with the plugin name in it. This way we can just use log.Info and
// friends to log.
var log = clog.NewWithPlugin("ecs_remap")

type cidr struct {
	ip     net.IP
	family uint16
	mask   uint8
}

// Ecs is an example plugin to show how to write a plugin.
type Ecs struct {
	Next   plugin.Handler
	lookup map[netip.Addr]cidr
}

// setupEdns0Opt will retrieve the EDNS0 OPT or create it if it does not exist.
func setupEdns0Opt(r *dns.Msg) *dns.OPT {
	o := r.IsEdns0()
	if o == nil {
		r.SetEdns0(4096, false)
		o = r.IsEdns0()
	}
	return o
}

// ServeDNS implements the plugin.Handler interface. This method gets called when example is used
// in a Server.
func (e *Ecs) ServeDNS(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	var srcOrig net.IP
	ip := w.RemoteAddr()
	if i, ok := ip.(*net.UDPAddr); ok {
		srcOrig = i.IP
	}
	if i, ok := ip.(*net.TCPAddr); ok {
		srcOrig = i.IP
	}

	var src netip.Addr
	tmp := srcOrig.To4()
	if tmp != nil {
		src, _ = netip.AddrFromSlice(tmp)
	} else {
		src, _ = netip.AddrFromSlice(srcOrig)
	}

	var entry cidr
	var ok bool
	if entry, ok = e.lookup[src]; !ok {
		return plugin.NextOrFailure(e.Name(), e.Next, ctx, w, r)
	}

	// Do not modify the query of the client: it is needed to generate its response.
	ew := newEcsWriter(w, r)
	r = r.Copy()
	o := setupEdns0Opt(r)

	var ecs *dns.EDNS0_SUBNET
	for _, s := range o.Option {
		if ecs, ok = s.(*dns.EDNS0_SUBNET); ok {
			break
		}
	}

	// add option if not found
	if ecs == nil {
		ecs = &dns.EDNS0_SUBNET{Code: dns.EDNS0SUBNET}
		o.Option = append(o.Option, ecs)
	}

	ecs.SourceNetmask = entry.mask
	ecs.Address = entry.ip
	ecs.Family = entry.family
	ecs.SourceScope = 0

	return plugin.NextOrFailure(e.Name(), e.Next, ctx, ew, r)
}

// ecsWriter makes the EDNS data of responses match the original query.
//
// See RFC 7871 section 7.2: the ECS option must only be present if the client
// sent one, and FAMILY, SOURCE PREFIX-LENGTH and ADDRESS must be the same.
type ecsWriter struct {
	dns.ResponseWriter
	edns bool              // whether the client sent an OPT record.
	ecs  *dns.EDNS0_SUBNET // option sent by the client, nil if there was none.
}

func newEcsWriter(w dns.ResponseWriter, r *dns.Msg) *ecsWriter {
	ew := &ecsWriter{ResponseWriter: w}
	if o := r.IsEdns0(); o != nil {
		ew.edns = true
		for _, s := range o.Option {
			if ecs, ok := s.(*dns.EDNS0_SUBNET); ok {
				c := *ecs
				ew.ecs = &c
				break
			}
		}
	}
	return ew
}

// WriteMsg implements the dns.ResponseWriter interface.
func (w *ecsWriter) WriteMsg(res *dns.Msg) error {
	res = res.Copy()

	if !w.edns {
		extra := make([]dns.RR, 0, len(res.Extra))
		for _, rr := range res.Extra {
			if rr.Header().Rrtype != dns.TypeOPT {
				extra = append(extra, rr)
			}
		}
		res.Extra = extra
		return w.ResponseWriter.WriteMsg(res)
	}

	o := res.IsEdns0()
	if o == nil {
		if w.ecs == nil {
			return w.ResponseWriter.WriteMsg(res)
		}
		o = setupEdns0Opt(res)
	}
	options := make([]dns.EDNS0, 0, len(o.Option)+1)
	for _, s := range o.Option {
		if _, ok := s.(*dns.EDNS0_SUBNET); !ok {
			options = append(options, s)
		}
	}
	if w.ecs != nil {
		// The answer was selected using the source address of the client, not
		// its ECS option: it must not be reused for other subnets.
		ecs := *w.ecs
		ecs.SourceScope = ecs.SourceNetmask
		options = append(options, &ecs)
	}
	o.Option = options

	return w.ResponseWriter.WriteMsg(res)
}

// Name implements the Handler interface.
func (e *Ecs) Name() string { return "ecs_remap" }
