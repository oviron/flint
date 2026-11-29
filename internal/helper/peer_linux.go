package helper

import (
	"log"
	"net"

	"golang.org/x/sys/unix"
)

// OnlyFor lets through the connections of the user the helper serves, and of
// root. The socket file is that user's alone already; the kernel's word on who
// connected holds also if the file's rights were changed.
func OnlyFor(l net.Listener, uid int) net.Listener { return peerListener{l, uid} }

type peerListener struct {
	net.Listener
	uid int
}

func (p peerListener) Accept() (net.Conn, error) {
	for {
		conn, err := p.Listener.Accept()
		if err != nil {
			return nil, err
		}
		switch peer, err := peerUID(conn); {
		case err != nil:
			log.Printf("refused a connection: who made it is unknown: %v", err)
		case peer != p.uid && peer != 0:
			log.Printf("refused a connection from uid %d", peer)
		default:
			return conn, nil
		}
		conn.Close()
	}
}

// peerUID asks the kernel who is at the other end of a unix socket.
func peerUID(conn net.Conn) (int, error) {
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return -1, net.UnknownNetworkError(conn.LocalAddr().Network())
	}
	raw, err := unixConn.SyscallConn()
	if err != nil {
		return -1, err
	}
	var cred *unix.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return -1, err
	}
	if credErr != nil {
		return -1, credErr
	}
	return int(cred.Uid), nil
}
