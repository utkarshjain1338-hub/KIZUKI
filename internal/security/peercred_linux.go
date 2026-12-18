//go:build linux

package security

import (
	"fmt"
	"net"
	"os"

	"github.com/utkarshjain1338-hub/KIZUKI/internal/domain"
	"golang.org/x/sys/unix"
)

// PeerCredListener wraps a Unix domain socket net.Listener and enforces SO_PEERCRED
// UID matching on every accepted connection before handing it to upper layers.
type PeerCredListener struct {
	net.Listener
	ExpectedUID uint32
}

// NewPeerCredListener wraps ln to reject any peer whose effective UID != expectedUID.
func NewPeerCredListener(ln net.Listener, expectedUID uint32) *PeerCredListener {
	return &PeerCredListener{
		Listener:    ln,
		ExpectedUID: expectedUID,
	}
}

// Accept waits for the next connection and verifies SO_PEERCRED UID.
func (l *PeerCredListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		uc, ok := conn.(*net.UnixConn)
		if !ok {
			_ = conn.Close()
			return nil, fmt.Errorf("%w: non-unix connection rejected", domain.ErrUnauthorized)
		}
		uid, err := readPeerUID(uc)
		if err != nil || uid != l.ExpectedUID {
			_ = conn.Close()
			if err != nil {
				continue
			}
			continue
		}
		return conn, nil
	}
}

func readPeerUID(uc *net.UnixConn) (uint32, error) {
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, err
	}
	var (
		ucred   *unix.Ucred
		sockErr error
	)
	if err := raw.Control(func(fd uintptr) {
		ucred, sockErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return 0, err
	}
	if sockErr != nil {
		return 0, sockErr
	}
	return ucred.Uid, nil
}

// CurrentUID returns the current process UID as uint32.
func CurrentUID() uint32 {
	return uint32(os.Getuid())
}
