//go:build linux && shtorm_extended && with_quic

package runtime

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestV2RayNativeProtectSocketHandoff(t *testing.T) {
	t.Run("mkcp", func(t *testing.T) {
		testMKCPNativeTLSTrafficAndRetirement(t, func(t *testing.T, outbound map[string]any) {
			outbound["protect_path"] = witnessNativeProtectSockets(t, unix.IPPROTO_UDP, 4)
		})
	})
	testXHTTPNativeTrafficAndRestart(t, []string{"shared-download", "http3"}, func(t *testing.T, mode string, outbound map[string]any) {
		if mode == "http3" {
			outbound["protect_path"] = witnessNativeProtectSockets(t, unix.IPPROTO_UDP, 2)
			return
		}
		// Each generation opens separate upload and download HTTP clients.
		outbound["protect_path"] = witnessNativeProtectSockets(t, unix.IPPROTO_TCP, 4)
	})
}

// Observe the descriptor that the native outer dialer hands to protect_path.
// The service-profile fixture independently qualifies privileged admission.
func witnessNativeProtectSockets(t *testing.T, protocol, minimum int) string {
	t.Helper()
	path, _ := witnessNativeProtectSocketDecision(t, protocol, minimum, true)
	return path
}

func witnessNativeProtectSocketDecision(t *testing.T, protocol, minimum int, admit bool) (string, <-chan struct{}) {
	t.Helper()
	root, err := os.MkdirTemp("", "sui-protect-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(root) })
	path := filepath.Join(root, "socket")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	var seen atomic.Int32
	observed := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		for {
			conn, err := listener.AcceptUnix()
			if errors.Is(err, net.ErrClosed) {
				done <- nil
				return
			}
			if err == nil {
				err = observeNativeProtectSocket(conn, protocol, admit)
				_ = conn.Close()
			}
			if err != nil {
				_ = listener.Close()
				done <- err
				return
			}
			if seen.Add(1) == 1 {
				close(observed)
			}
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
		if actual := int(seen.Load()); actual < minimum {
			t.Errorf("protect_path observed %d sockets for protocol %d, want at least %d", actual, protocol, minimum)
		}
	})
	return path, observed
}

func observeNativeProtectSocket(conn *net.UnixConn, want int, admit bool) error {
	if err := conn.SetDeadline(time.Now().Add(time.Second)); err != nil {
		return err
	}
	var payload [2]byte
	oob := make([]byte, unix.CmsgSpace(4))
	n, oobn, flags, _, err := conn.ReadMsgUnix(payload[:], oob)
	if err != nil {
		return err
	}
	messages, err := unix.ParseSocketControlMessage(oob[:oobn])
	if err != nil {
		return err
	}
	var descriptors []int
	for i := range messages {
		rights, err := unix.ParseUnixRights(&messages[i])
		if err != nil {
			return err
		}
		for _, fd := range rights {
			defer unix.Close(fd)
			descriptors = append(descriptors, fd)
		}
	}
	if n != 1 || payload[0] != 1 || flags&(unix.MSG_TRUNC|unix.MSG_CTRUNC) != 0 || len(descriptors) != 1 {
		return errors.New("invalid protect_path socket message")
	}
	protocol, err := unix.GetsockoptInt(descriptors[0], unix.SOL_SOCKET, unix.SO_PROTOCOL)
	if err != nil {
		return err
	}
	if protocol != want {
		return fmt.Errorf("native dialer handed off protocol %d, want %d", protocol, want)
	}
	if _, err := unix.Getpeername(descriptors[0]); !errors.Is(err, unix.ENOTCONN) {
		return fmt.Errorf("native dialer did not hand off an unconnected socket: %v", err)
	}
	if !admit {
		return nil
	}
	_, err = conn.Write([]byte{1})
	return err
}
