package proc

import (
	"fmt"
	"net"
	"time"
)

// PortFree reports whether a TCP listener can be opened on the loopback port.
func PortFree(port int) bool {
	if port <= 0 {
		return true
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

// WaitPortFree polls until the port is free or the deadline passes.
func WaitPortFree(port int, timeout time.Duration) bool {
	if port <= 0 {
		return true
	}
	deadline := time.Now().Add(timeout)
	for {
		if PortFree(port) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(250 * time.Millisecond)
	}
}
