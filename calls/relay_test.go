package calls

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pion/turn/v5"
	"github.com/pion/webrtc/v4"

	bk "github.com/ckluis/binnenkern/framework"
)

func relaying(t *testing.T, o Relay, address ...string) (s *Server, at string) {
	var e error
	for range 5 {
		at = fmt.Sprintf("127.0.0.1:%d", freePort(t))
		if o.Listen, o.Public = at, at; o.Certificate != "" {
			o.Public = "localhost" + at[len("127.0.0.1"):]
		}
		if s, e = Listen(Options{Port: freePort(t), Address: address, Relay: &o}); e == nil {
			t.Cleanup(func() { s.Close() })
			return s, at
		}
	}
	t.Fatal(e)
	return
}

// TestCallThroughTheRelay lets one person come in through the relay alone.
func TestCallThroughTheRelay(t *testing.T) {
	for _, address := range [][]string{nil, {"203.0.113.7"}} {
		s, at := relaying(t, Relay{}, address...)
		way := s.Ways()[0]
		if way.URLs[0] != "turns:"+at+"?transport=tcp" {
			t.Fatal(way)
		}
		// A proxy ends TLS here, so this test comes without it.
		only := webrtc.Configuration{ICETransportPolicy: webrtc.ICETransportPolicyRelay, ICEServers: []webrtc.ICEServer{{URLs: []string{"turn:" + at + "?transport=tcp"}, Username: way.Username, Credential: way.Credential}}}
		a, b := enter(t, s, "a", 100, only), enter(t, s, "b", 200, only)
		a.hears("b", bk.CallSound)
		b.hears("a", bk.CallCamera)
		s.Share("room", "a")
		b.hears("a", bk.CallScreen)
		b.away()
		s.Leave("room", "b")
	}
}

func TestRelayLeadsToCallsOnly(t *testing.T) {
	s, at := relaying(t, Relay{})
	other, e := net.ListenPacket("udp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer other.Close()
	client := func(user, password string) (*turn.Client, net.PacketConn, error) {
		c, e := net.Dial("tcp", at)
		if e != nil {
			t.Fatal(e)
		}
		x, e := turn.NewClient(&turn.ClientConfig{TURNServerAddr: at, STUNServerAddr: at, Conn: turn.NewSTUNConn(c), Username: user, Password: password, Realm: relayRealm})
		if e != nil {
			t.Fatal(e)
		}
		if e = x.Listen(); e != nil {
			t.Fatal(e)
		}
		t.Cleanup(x.Close)
		line, e := x.Allocate()
		return x, line, e
	}
	way := s.Ways()[0]
	for _, x := range [][2]string{{way.Username, "wrong"}, {"1-abc", s.relay.password("1-abc")}, {"", ""}, {"9999999999-abc", way.Credential}} {
		if _, _, e := client(x[0], x[1]); e == nil {
			t.Fatalf("%q came in", x[0])
		}
	}
	_, line, e := client(way.Username, way.Credential)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = line.WriteTo([]byte("hello"), other.LocalAddr()); e != nil {
		t.Fatal(e)
	}
	other.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	if n, _, e := other.ReadFrom(make([]byte, 100)); e == nil {
		t.Fatalf("%d bytes reached another program", n)
	}
	for range mostMine - 1 {
		if _, _, e = client(way.Username, way.Credential); e != nil {
			t.Fatal(e)
		}
	}
	if _, _, e = client(way.Username, way.Credential); e == nil {
		t.Fatal("one browser takes any number of ways")
	}
}

func TestRelayCertificate(t *testing.T) {
	dir := t.TempDir()
	o := Relay{Certificate: filepath.Join(dir, "c.pem"), Key: filepath.Join(dir, "k.pem")}
	write := func(n int64, at time.Time) {
		key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		c := &x509.Certificate{SerialNumber: big.NewInt(n), Subject: pkix.Name{CommonName: "localhost"}, DNSNames: []string{"localhost"}, NotAfter: time.Now().Add(time.Hour)}
		raw, _ := x509.CreateCertificate(rand.Reader, c, c, key.Public(), key)
		k, _ := x509.MarshalECPrivateKey(key)
		os.WriteFile(o.Certificate, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw}), 0o600)
		os.WriteFile(o.Key, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: k}), 0o600)
		os.Chtimes(o.Certificate, at, at)
	}
	write(1, time.Now().Add(-time.Hour))
	_, at := relaying(t, o)
	c, e := tls.Dial("tcp", at, &tls.Config{InsecureSkipVerify: true})
	if e != nil {
		t.Fatal(e)
	}
	c.Close()
	x := &renewed{certificate: o.Certificate, key: o.Key}
	number := func() int64 {
		y, e := x.get(nil)
		if e != nil {
			t.Fatal(e)
		}
		return y.Leaf.SerialNumber.Int64()
	}
	if number() != 1 {
		t.Fatal("another certificate")
	}
	write(2, time.Now())
	x.looked = time.Time{}
	if number() != 2 {
		t.Fatal("the new certificate waits for a restart")
	}
	os.WriteFile(o.Certificate, nil, 0o600)
	x.looked = time.Time{}
	if number() != 2 {
		t.Fatal("half a file ends the calls")
	}
	for _, bad := range []Relay{{Public: "calls.example.com"}, {Public: "https://x:443"}, {Public: "x:443", Certificate: "only"}, {Public: "x:443", Certificate: "/no/c", Key: "/no/k", Listen: "127.0.0.1:0"}} {
		if s, e := Listen(Options{Port: freePort(t), Relay: &bad}); e == nil {
			s.Close()
			t.Fatalf("%+v works", bad)
		}
	}
}
