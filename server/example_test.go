package server_test

import (
	"log"
	"net"
	"net/http"
	"os"

	"github.com/wargasipil/san_acceptance/server"
)

// A server inside another Go program: always on a loopback address.
func Example() {
	dir, err := os.MkdirTemp("", "san_acceptance")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	srv, err := server.New(server.Config{DataDir: dir})
	if err != nil {
		log.Fatal(err)
	}
	defer srv.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	go http.Serve(ln, srv.Handler())
	// Clients reach it at "http://" + ln.Addr().String(), e.g. with
	// client.New from github.com/wargasipil/san_acceptance/client.
}
