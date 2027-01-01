package calls

import (
	"errors"
	"net"
	"net/netip"
	"runtime"

	"github.com/pion/transport/v5"
	"github.com/pion/transport/v5/stdnet"
)

// mostLanes is how many packets leave at the same moment. One file descriptor
// sends one packet after the other, and that stops at about 80,000 a second,
// however many processors there are.
const mostLanes = 4

// lanes opens ports that several packets can leave through at once.
type lanes struct{ transport.Net }

func newLanes() (lanes, error) {
	n, e := stdnet.NewNet()
	return lanes{n}, e
}

// port is one socket with several descriptors. What comes in, comes in at the
// first one. Packets for the same browser take the same lane, so they stay in
// order.
type port struct {
	*net.UDPConn
	out []*net.UDPConn
}

func (n lanes) ListenUDP(network string, a *net.UDPAddr) (transport.UDPConn, error) {
	c, e := net.ListenUDP(network, a)
	if e != nil {
		return nil, e
	}
	p := &port{c, []*net.UDPConn{c}}
	for len(p.out) < min(mostLanes, runtime.GOMAXPROCS(0)) {
		f, e := c.File()
		if e != nil {
			break // Windows has no such thing, and one lane works as well.
		}
		x, e := net.FilePacketConn(f)
		f.Close()
		if e != nil {
			break
		}
		p.out = append(p.out, x.(*net.UDPConn))
	}
	return p, nil
}
func (p *port) lane(to netip.AddrPort) *net.UDPConn {
	return p.out[int(to.Port())%len(p.out)]
}
func (p *port) WriteToUDPAddrPort(b []byte, to netip.AddrPort) (int, error) {
	return p.lane(to).WriteToUDPAddrPort(b, to)
}

// WriteToAddrPort is the name that Pion asks for.
func (p *port) WriteToAddrPort(b []byte, to netip.AddrPort) (int, error) {
	return p.WriteToUDPAddrPort(b, to)
}
func (p *port) WriteTo(b []byte, to net.Addr) (int, error) {
	if u, ok := to.(*net.UDPAddr); ok {
		return p.lane(u.AddrPort()).WriteTo(b, to)
	}
	return p.UDPConn.WriteTo(b, to)
}
func (p *port) Close() (e error) {
	for _, c := range p.out {
		e = errors.Join(e, c.Close())
	}
	return
}
