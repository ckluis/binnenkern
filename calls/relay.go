package calls

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/logging"
	"github.com/pion/turn/v5"

	bk "github.com/ckluis/binnenkern/framework"
)

// Relay is a second way to the calls for networks that let nothing through but
// websites. To such a network it looks like one: a connection with TLS to a
// name, usually at port 443. It leads to the calls of this server and nowhere
// else, so it is of no use to anybody who wants to reach another computer.
type Relay struct {
	// Public is the name and port that browsers use, such as
	// calls.example.com:443.
	Public string
	// Listen is where this server waits. Without a certificate a proxy in front
	// of it ends TLS, so it waits at 127.0.0.1:3479 unless told otherwise.
	Listen string
	// Certificate and Key name files, when this server ends TLS itself.
	Certificate, Key string
}

const (
	relayRealm = "calls"
	relayLasts = 24 * time.Hour // of a password, longer than any call
	relayEarly = 10 * time.Second
	relayQuiet = 2 * time.Minute // a browser in a call says something all the time
	mostRelays = 2000            // connections at once
	mostMine   = 4               // of one browser, which comes back after a lost line
	mostPeers  = 16              // addresses that this server can have
)

type relay struct {
	public string
	secret [32]byte
	port   int
	server *turn.Server
	open   atomic.Int64

	mu   sync.Mutex
	mine map[string]int
}

func (o Relay) start(port int, quiet logging.LoggerFactory) (*relay, error) {
	host, at, e := net.SplitHostPort(o.Public)
	if n, x := strconv.Atoi(at); e != nil || x != nil || n < 1 || n > 65535 || host == "" || strings.ContainsAny(host, "/?@ ") {
		return nil, fmt.Errorf("the second way for calls needs a name and a port, such as calls.example.com:443, not %q", o.Public)
	}
	if (o.Certificate == "") != (o.Key == "") {
		return nil, errors.New("the second way for calls needs a certificate and its key, or neither")
	}
	listen := o.Listen
	if listen == "" {
		if listen = "127.0.0.1:3479"; o.Certificate != "" {
			listen = ":" + at
		}
	}
	r := &relay{public: o.Public, port: port, mine: map[string]int{}}
	if _, e := rand.Read(r.secret[:]); e != nil {
		return nil, e
	}
	var line net.Listener
	if line, e = net.Listen("tcp", listen); e != nil {
		return nil, fmt.Errorf("the second way for calls cannot use %s: %w", listen, e)
	}
	line = &patient{line, &r.open}
	if o.Certificate != "" {
		pair := &renewed{certificate: o.Certificate, key: o.Key}
		if _, e := pair.get(nil); e != nil {
			line.Close()
			return nil, fmt.Errorf("the certificate for calls cannot be read: %w", e)
		}
		line = tls.NewListener(line, &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: pair.get})
	}
	r.server, e = turn.NewServer(turn.ServerConfig{
		Realm: relayRealm, LoggerFactory: quiet,
		// A browser that comes over IPv6 has to reach the calls at an IPv4 address
		// as well.
		StrictAddressFamily: true,
		AuthHandler:         r.knows,
		QuotaHandler: func(user, _ string, _ net.Addr) bool {
			r.mu.Lock()
			defer r.mu.Unlock()
			return r.mine[user] < mostMine
		},
		ListenerConfigs: []turn.ListenerConfig{{Listener: line, RelayAddressGenerator: r}},
	})
	if e != nil {
		line.Close()
		return nil, e
	}
	return r, nil
}

// password belongs to a name that says until when it works, so nothing has to
// be kept.
func (r *relay) password(user string) string {
	h := hmac.New(sha256.New, r.secret[:])
	h.Write([]byte(user))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}
func (r *relay) way() bk.CallWay {
	user := fmt.Sprintf("%d-%s", time.Now().Add(relayLasts).Unix(), rand.Text())
	return bk.CallWay{URLs: []string{"turns:" + r.public + "?transport=tcp"}, Username: user, Credential: r.password(user)}
}
func (r *relay) knows(x *turn.RequestAttributes) (string, []byte, bool) {
	until, _, _ := strings.Cut(x.Username, "-")
	n, e := strconv.ParseInt(until, 10, 64)
	if e != nil || time.Now().Unix() > n || x.Realm != relayRealm {
		return "", nil, false
	}
	return x.Username, turn.GenerateAuthKey(x.Username, relayRealm, r.password(x.Username)), true
}

// Validate, AllocatePacketConn, AllocateListener and AllocateConn are asked by
// the library when a browser wants to reach somebody.
func (r *relay) Validate() error { return nil }

var errOnlyCalls = errors.New("this leads to calls only")

func (r *relay) AllocateListener(turn.AllocateListenerConfig) (net.Listener, net.Addr, error) {
	return nil, nil, errOnlyCalls
}
func (r *relay) AllocateConn(turn.AllocateConnConfig) (net.Conn, error) { return nil, errOnlyCalls }

func (r *relay) AllocatePacketConn(x turn.AllocateListenerConfig) (net.PacketConn, net.Addr, error) {
	r.mu.Lock()
	r.mine[x.UserID]++
	r.mu.Unlock()
	out := &inward{relay: r, user: x.UserID, to: map[string]*net.UDPConn{}, in: make(chan parcel, 256), end: make(chan struct{})}
	// Nobody can send anything to this address. It stands for the relay in what
	// the browser is told, and has to look like one.
	return out, out.LocalAddr(), nil
}

// inward passes what a browser sends on to the calls of this computer. The
// browser names one of the addresses of the server, and gets its answers from
// the same one. Anything else that it wants to reach is left out.
type inward struct {
	relay *relay
	user  string
	mu    sync.Mutex
	to    map[string]*net.UDPConn
	in    chan parcel
	end   chan struct{}
	over  bool
}
type parcel struct {
	data []byte
	from net.Addr
}

func (x *inward) line(to *net.UDPAddr) (*net.UDPConn, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.over {
		return nil, net.ErrClosed
	}
	if c := x.to[to.String()]; c != nil {
		return c, nil
	}
	if len(x.to) >= mostPeers {
		return nil, nil
	}
	c, e := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: x.relay.port})
	if e != nil {
		return nil, e
	}
	x.to[to.String()] = c
	go func() {
		b := make([]byte, 2048)
		for {
			n, e := c.Read(b)
			if errors.Is(e, net.ErrClosed) {
				return
			}
			if e != nil {
				// Nobody listened for a moment.
				time.Sleep(50 * time.Millisecond)
				continue
			}
			select {
			case x.in <- parcel{append([]byte(nil), b[:n]...), to}:
			case <-x.end:
				return
			default: // Late sound is of no use.
			}
		}
	}()
	return c, nil
}
func (x *inward) WriteTo(b []byte, to net.Addr) (int, error) {
	at, ok := to.(*net.UDPAddr)
	if !ok || at.Port != x.relay.port {
		return len(b), nil
	}
	c, e := x.line(at)
	if e != nil {
		return 0, e
	}
	if c != nil {
		_, _ = c.Write(b)
	}
	return len(b), nil
}
func (x *inward) ReadFrom(b []byte) (int, net.Addr, error) {
	select {
	case p := <-x.in:
		return copy(b, p.data), p.from, nil
	case <-x.end:
		return 0, nil, net.ErrClosed
	}
}
func (x *inward) Close() error {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.over {
		return nil
	}
	x.over = true
	close(x.end)
	for _, c := range x.to {
		c.Close()
	}
	x.relay.mu.Lock()
	defer x.relay.mu.Unlock()
	if x.relay.mine[x.user]--; x.relay.mine[x.user] <= 0 {
		delete(x.relay.mine, x.user)
	}
	return nil
}
func (x *inward) LocalAddr() net.Addr              { return &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 49152} }
func (x *inward) SetDeadline(time.Time) error      { return nil }
func (x *inward) SetReadDeadline(time.Time) error  { return nil }
func (x *inward) SetWriteDeadline(time.Time) error { return nil }

// patient lets go of connections that say nothing, and takes only so many.
type patient struct {
	net.Listener
	open *atomic.Int64
}

func (l *patient) Accept() (net.Conn, error) {
	for {
		c, e := l.Listener.Accept()
		if e != nil {
			return nil, e
		}
		if l.open.Add(1) > mostRelays {
			l.open.Add(-1)
			c.Close()
			continue
		}
		return &patientConn{Conn: c, open: l.open}, nil
	}
}

type patientConn struct {
	net.Conn
	open  *atomic.Int64
	heard bool // only one part of the library reads
	once  sync.Once
}

func (c *patientConn) Read(b []byte) (int, error) {
	wait := relayEarly
	if c.heard {
		wait = relayQuiet
	}
	_ = c.SetReadDeadline(time.Now().Add(wait))
	n, e := c.Conn.Read(b)
	c.heard = c.heard || n > 0
	return n, e
}
func (c *patientConn) Close() error {
	c.once.Do(func() { c.open.Add(-1) })
	return c.Conn.Close()
}

// renewed reads a certificate again when its file changed, so that a new one
// needs no restart.
type renewed struct {
	certificate, key string
	mu               sync.Mutex
	at, looked       time.Time
	now              *tls.Certificate
}

func (x *renewed) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.now != nil && time.Since(x.looked) < time.Minute {
		return x.now, nil
	}
	x.looked = time.Now()
	info, e := os.Stat(x.certificate)
	if e == nil && x.now != nil && info.ModTime().Equal(x.at) {
		return x.now, nil
	}
	var pair tls.Certificate
	if e == nil {
		pair, e = tls.LoadX509KeyPair(x.certificate, x.key)
	}
	if e != nil {
		if x.now != nil {
			// Half of a new one may be there. The old one works until then.
			return x.now, nil
		}
		return nil, e
	}
	x.now, x.at = &pair, info.ModTime()
	return x.now, nil
}
