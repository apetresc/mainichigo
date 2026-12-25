package daemon

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The control socket lets "mainichigo status" and friends talk to the running
// wallpaper: one word in, one JSON object out.

// Request is a command from the socket.
type Request struct {
	Name  string
	reply func(Status)
}

// ErrNotRunning means nothing answered.
var ErrNotRunning = errors.New("mainichigo is not running")

func socketPath(cacheDir string) string {
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		return filepath.Join(dir, "mainichigo.sock")
	}
	return filepath.Join(cacheDir, "control.sock")
}

// Listen claims the socket. It fails if another copy is already running.
func Listen(cacheDir string) (<-chan Request, func(), error) {
	path := socketPath(cacheDir)
	if _, err := Send(cacheDir, "status"); err == nil {
		return nil, nil, errors.New("mainichigo is already running")
	}
	os.Remove(path) // left over from a crash
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, nil, err
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, nil, err
	}
	_ = os.Chmod(path, 0o600)
	requests := make(chan Request)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go serve(c, requests)
		}
	}()
	return requests, func() { l.Close() }, nil
}

func serve(c net.Conn, requests chan<- Request) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(30 * time.Second))
	word, err := bufio.NewReaderSize(c, 64).ReadString('\n')
	if err != nil {
		return
	}
	done := make(chan Status, 1)
	select {
	case requests <- Request{strings.TrimSpace(word), func(s Status) { done <- s }}:
		_ = json.NewEncoder(c).Encode(<-done)
	case <-time.After(25 * time.Second):
	}
}

// Send passes a command to the running copy and returns its status.
func Send(cacheDir, command string) (Status, error) {
	var s Status
	c, err := net.DialTimeout("unix", socketPath(cacheDir), time.Second)
	if err != nil {
		return s, ErrNotRunning
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(30 * time.Second))
	if _, err := c.Write([]byte(command + "\n")); err != nil {
		return s, err
	}
	return s, json.NewDecoder(c).Decode(&s)
}
