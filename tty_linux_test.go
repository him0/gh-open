package main

import (
	"bufio"
	"fmt"
	"os"
	"syscall"
	"testing"
	"unsafe"
)

// openPTY returns both ends of a pseudo-terminal.
func openPTY(t *testing.T) (master, slave *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal available: %v", err)
	}
	t.Cleanup(func() { master.Close() })

	var unlock, n int32
	for req, arg := range map[uintptr]*int32{syscall.TIOCSPTLCK: &unlock, syscall.TIOCGPTN: &n} {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), req, uintptr(unsafe.Pointer(arg))); errno != 0 {
			t.Fatal(errno)
		}
	}
	slave, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { slave.Close() })
	return master, slave
}

func TestColorizeOutputOnTerminal(t *testing.T) {
	_, slave := openPTY(t)
	setGlobal(t, &os.Stdout, slave)
	for flagValue, want := range map[string]bool{"never": false, "auto": true, "unknown": true} {
		t.Run(flagValue, func(t *testing.T) {
			setGlobal(t, &colorFlag, flagValue)
			if got := colorizeOutput(); got != want {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}

func TestVerboseLogOnTerminal(t *testing.T) {
	tests := []struct{ color, want string }{
		{"always", "\033[35m$ cmd a b\033[0m\r\n"},
		{"never", "$ cmd a b\r\n"},
	}
	for _, tt := range tests {
		t.Run(tt.color, func(t *testing.T) {
			newRepoEnv(t, "main", "origin", originURL)
			runMain(t, "--list", "--verbose", "--color="+tt.color) // sets the verbose and color state

			master, slave := openPTY(t)
			setGlobal(t, &os.Stderr, slave)
			verboseLog("cmd", []string{"a", "b"})
			got, err := bufio.NewReader(master).ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
