package engine

import (
	"context"
	"net"
	"net/netip"
	"sync"

	"github.com/sipcapture/gossipper/internal/sip"
)

// maxResponseRoutes bounds the per-call table; a call has few open server
// transactions at a time.
const maxResponseRoutes = 64

// responseRoutes sends a UDP client's responses back to where the request
// came from. RFC 3261 §18.2.2 with RFC 3581 (received/rport) comes down to
// the request's source address. Only requests from a peer other than the
// remote address are remembered, keyed by top-Via branch: e.g. a PBX that
// sends NOTIFY after REFER straight to our Contact while the call goes
// through a proxy. Everything else still goes to the remote address, as in
// SIPp. One instance per call.
type responseRoutes struct {
	mu       sync.Mutex
	byBranch map[string]*net.UDPAddr
}

// noteRequest records the source of a received request that did not come
// from remote.
func (r *responseRoutes) noteRequest(msg *sip.Message, remote *net.UDPAddr) {
	if msg == nil || msg.StatusCode != 0 || msg.Method == "" || !msg.Source.IsValid() {
		return
	}
	branch, ok := sip.ViaBranch(msg.Headers)
	if !ok || branch == "" {
		return
	}
	src := net.UDPAddrFromAddrPort(netip.AddrPortFrom(msg.Source.Addr().Unmap(), msg.Source.Port()))
	fromRemote := remote != nil && src.IP.Equal(remote.IP) && src.Port == remote.Port
	r.mu.Lock()
	defer r.mu.Unlock()
	if fromRemote {
		delete(r.byBranch, branch)
		return
	}
	if r.byBranch == nil {
		r.byBranch = make(map[string]*net.UDPAddr)
	} else if len(r.byBranch) >= maxResponseRoutes {
		clear(r.byBranch)
	}
	r.byBranch[branch] = src
}

// dest returns where payload goes: the recorded source when payload is a
// response to a remembered request, remote otherwise.
func (r *responseRoutes) dest(payload []byte, remote *net.UDPAddr) *net.UDPAddr {
	r.mu.Lock()
	empty := len(r.byBranch) == 0
	r.mu.Unlock()
	if empty {
		return remote
	}
	branch, ok := sip.ResponseViaBranch(payload)
	if !ok {
		return remote
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if src, ok := r.byBranch[branch]; ok {
		return src
	}
	return remote
}

// receive wraps a call's receive func so every request's source is noted.
// remote returns the call's current remote address.
func (r *responseRoutes) receive(recv func(context.Context) (*sip.Message, error), remote func() *net.UDPAddr) func(context.Context) (*sip.Message, error) {
	return func(ctx context.Context) (*sip.Message, error) {
		msg, err := recv(ctx)
		if err == nil {
			r.noteRequest(msg, remote())
		}
		return msg, err
	}
}
