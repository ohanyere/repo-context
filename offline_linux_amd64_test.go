//go:build integration && linux && amd64

package main

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

// Deny socket creation across all threads of a disposable child and its descendants.
func TestOffline(t *testing.T) {
	if os.Getenv("OFFLINE_CHILD") != "1" {
		cmd := exec.CommandContext(t.Context(), "/proc/self/exe", "-test.run=^TestOffline$", "-test.v")
		cmd.Env = append(os.Environ(), "OFFLINE_CHILD=1")
		out, e := cmd.CombinedOutput()
		t.Log(strings.TrimSpace(string(out)))
		if e != nil {
			t.Fatal(e)
		}
		return
	}
	filters := [...]syscall.SockFilter{
		{Code: 0x20, K: 0}, // load syscall number
		{Code: 0x15, K: syscall.SYS_SOCKET, Jf: 1},
		{Code: 0x06, K: 0x50000 | uint32(syscall.EPERM)},
		{Code: 0x06, K: 0x7fff0000},
	}
	prog := syscall.SockFprog{Len: uint16(len(filters)), Filter: &filters[0]}
	if _, _, e := syscall.RawSyscall6(syscall.SYS_PRCTL, 38, 1, 0, 0, 0, 0); e != 0 {
		t.Fatal(e)
	}
	const seccomp = 317
	// Linux copies this fixed-size filter synchronously. Both the descriptor
	// and its backing array stay live until the syscall returns.
	ret, _, e := syscall.RawSyscall(seccomp, 1, 1, uintptr(unsafe.Pointer(&prog)))
	runtime.KeepAlive(&prog)
	if e != 0 || ret != 0 {
		t.Fatal(e)
	}
	if conn, e := net.Dial("tcp4", "127.0.0.1:1"); !errors.Is(e, syscall.EPERM) {
		if conn != nil {
			if err := conn.Close(); err != nil {
				t.Error(err)
			}
		}
		t.Fatalf("expected blocked socket, got %v", e)
	}
	t.Log("socket denied with EPERM")
	if len(readReport(t, "testdata/mixed").Services) != 2 {
		t.Fatal("offline scan")
	}
}
