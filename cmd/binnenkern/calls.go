package main

import (
	"log"
	"os"
	"strconv"
	"strings"

	"github.com/ckluis/binnenkern/calls"
	bk "github.com/ckluis/binnenkern/framework"
)

// callsHere passes sound and pictures on, when BINNENKERN_CALLS names a port.
var callsHere bk.CallServer

func startCalls() (stop func()) {
	port := os.Getenv("BINNENKERN_CALLS")
	if port == "" {
		return func() {}
	}
	n, e := strconv.Atoi(port)
	if e != nil || n < 1 || n > 65535 {
		log.Fatal("BINNENKERN_CALLS is the number of a port, such as 3478")
	}
	// The address is only needed where this computer does not have its public
	// address itself.
	address := strings.FieldsFunc(os.Getenv("BINNENKERN_CALLS_ADDRESS"), func(r rune) bool { return r == ',' || r == ' ' })
	o := calls.Options{Port: n, Address: address}
	if way := os.Getenv("BINNENKERN_CALLS_RELAY"); way != "" {
		o.Relay = &calls.Relay{Public: way, Listen: os.Getenv("BINNENKERN_CALLS_RELAY_LISTEN"), Certificate: os.Getenv("BINNENKERN_CALLS_RELAY_CERTIFICATE"), Key: os.Getenv("BINNENKERN_CALLS_RELAY_KEY")}
	}
	s, e := calls.Listen(o)
	if e != nil {
		log.Fatal(e)
	}
	callsHere = s
	return func() { s.Close() }
}
