//go:build unix && !darwin

package desktop

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"
)

// This file speaks the Wayland wire format: each message is an object number,
// an opcode, a length, and arguments packed into 32-bit words.

type wlConn struct {
	sock *net.UnixConn
	next uint32 // last object number handed out
	free []uint32
	in   []byte
}

type wlMessage struct {
	object uint32
	opcode uint16
	args   wlArgs
}

func dialWayland() (*wlConn, error) {
	var sock net.Conn
	if s := os.Getenv("WAYLAND_SOCKET"); s != "" {
		fd, err := strconv.Atoi(s)
		if err != nil {
			return nil, fmt.Errorf("bad WAYLAND_SOCKET: %w", err)
		}
		f := os.NewFile(uintptr(fd), "wayland")
		defer f.Close()
		if sock, err = net.FileConn(f); err != nil {
			return nil, err
		}
	} else {
		path := os.Getenv("WAYLAND_DISPLAY")
		if path == "" {
			path = "wayland-0"
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), path)
		}
		var err error
		if sock, err = net.Dial("unix", path); err != nil {
			return nil, err
		}
	}
	u, ok := sock.(*net.UnixConn)
	if !ok {
		return nil, errors.New("wayland: not a unix socket")
	}
	return &wlConn{sock: u, next: 1}, nil // object 1 is wl_display
}

func (c *wlConn) newID() uint32 {
	if n := len(c.free); n > 0 {
		id := c.free[n-1]
		c.free = c.free[:n-1]
		return id
	}
	c.next++
	return c.next
}

type wlFD int

// send marshals a request. Arguments may be uint32, int32, string or wlFD.
func (c *wlConn) send(object uint32, opcode uint16, args ...any) error {
	b := make([]byte, 8, 64)
	var oob []byte
	for _, a := range args {
		switch v := a.(type) {
		case uint32:
			b = binary.NativeEndian.AppendUint32(b, v)
		case int32:
			b = binary.NativeEndian.AppendUint32(b, uint32(v))
		case string:
			b = binary.NativeEndian.AppendUint32(b, uint32(len(v)+1))
			b = append(b, v...)
			b = append(b, make([]byte, 4-len(v)%4)...)
		case wlFD:
			oob = unix.UnixRights(int(v))
		default:
			panic(fmt.Sprintf("wayland: cannot send a %T", a))
		}
	}
	binary.NativeEndian.PutUint32(b, object)
	binary.NativeEndian.PutUint32(b[4:], uint32(len(b))<<16|uint32(opcode))
	_, _, err := c.sock.WriteMsgUnix(b, oob, nil)
	return err
}

// read blocks for the next event.
func (c *wlConn) read() (wlMessage, error) {
	for {
		if len(c.in) >= 8 {
			word := binary.NativeEndian.Uint32(c.in[4:])
			size := int(word >> 16)
			if size < 8 {
				return wlMessage{}, errors.New("wayland: malformed event")
			}
			if len(c.in) >= size {
				m := wlMessage{
					object: binary.NativeEndian.Uint32(c.in),
					opcode: uint16(word),
					args:   append(wlArgs(nil), c.in[8:size]...),
				}
				c.in = c.in[size:]
				return m, nil
			}
		}
		buf := make([]byte, 4096)
		n, err := c.sock.Read(buf)
		if n > 0 {
			c.in = append(c.in, buf[:n]...)
			continue
		}
		if err == nil {
			err = errors.New("wayland: connection closed")
		}
		return wlMessage{}, err
	}
}

// wlArgs decodes the arguments of an event in order. Reading past the end
// yields zeros, so a short event cannot crash us.
type wlArgs []byte

func (a *wlArgs) uint() uint32 {
	if len(*a) < 4 {
		*a = nil
		return 0
	}
	v := binary.NativeEndian.Uint32(*a)
	*a = (*a)[4:]
	return v
}

func (a *wlArgs) int() int { return int(int32(a.uint())) }

func (a *wlArgs) str() string {
	n := int(a.uint())
	if n <= 0 || n > len(*a) {
		*a = nil
		return ""
	}
	s := string((*a)[:n-1])
	*a = (*a)[min(len(*a), (n+3)&^3):]
	return s
}
