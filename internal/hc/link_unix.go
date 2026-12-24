package hc

import (
	"net"
)

func dialUnixSocket(path string) (Link, error) {
	return net.Dial("unix", path)
}
