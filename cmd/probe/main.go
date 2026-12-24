// Verify DNS and certificate trust on the A2. No HTTP, API key or image.
package main

import (
	"crypto/tls"
	"fmt"
	"net"
	"os"
	"time"
)

func main() {
	if len(os.Args) != 2 {
		panic("usage: probe host:port")
	}
	c, err := tls.DialWithDialer(&net.Dialer{Timeout: 8 * time.Second}, "tcp", os.Args[1], &tls.Config{MinVersion: tls.VersionTLS12})
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	defer c.Close()
	state := c.ConnectionState()
	fmt.Println("verified", tls.VersionName(state.Version), "chains", len(state.VerifiedChains))
}
