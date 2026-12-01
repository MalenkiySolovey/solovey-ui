//go:build linux && with_quic && with_naive_outbound

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	M "github.com/sagernet/sing/common/metadata"
	"golang.org/x/sys/unix"
)

func TestNaiveFixedSocketHandoff(t *testing.T) {
	for _, mode := range []struct {
		name     string
		quic     bool
		protocol int
	}{
		{"http2", false, unix.IPPROTO_TCP},
		{"http3", true, unix.IPPROTO_UDP},
	} {
		t.Run(mode.name, func(t *testing.T) {
			peer := newQUICFixture(t, "naive")
			tls := peer.inbound["tls"].(map[string]any)
			if !mode.quic {
				if err := peer.core.Stop(); err != nil {
					t.Fatal(err)
				}
				peer.inbound["network"] = "tcp"
				tls["alpn"] = []string{"h2"}
				if err := peer.core.StartWithBindings(peer.raw(), quicBindings(7, 9)); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { stopNaiveH2Peer(t, peer) })
			}
			for _, allow := range []bool{true, false} {
				t.Run(fmt.Sprintf("allow=%t", allow), func(t *testing.T) {
					protect, calls := naiveProtectWitness(t, mode.protocol, allow)
					client := NewCore()
					config, err := json.Marshal(map[string]any{
						"log": map[string]any{"level": "debug"},
						"outbounds": []any{map[string]any{
							"type": "naive", "tag": "selected", "server": "127.0.0.1", "server_port": peer.port,
							"username": "verified-7", "password": quicFixturePassword, "quic": mode.quic,
							"protect_path": protect,
							"tls":          map[string]any{"enabled": true, "server_name": "quic-fixture.invalid", "certificate": tls["certificate"]},
						}},
					})
					if err != nil {
						t.Fatal(err)
					}
					if err := client.Start(config); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() {
						if err := client.Stop(); err != nil {
							t.Error(err)
						}
					})
					ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
					defer cancel()
					stream, err := client.DialOutbound(ctx, "selected", "tcp", M.ParseSocksaddr(peer.echo.Addr().String()))
					if stream != nil {
						defer stream.Close()
						deadline, _ := ctx.Deadline()
						if err := stream.SetDeadline(deadline); err != nil {
							t.Fatal(err)
						}
					}
					var echoed [12]byte
					const nonce = "naive-socket"
					if err == nil {
						_, err = io.WriteString(stream, nonce)
					}
					if err == nil {
						_, err = io.ReadFull(stream, echoed[:])
					}
					t.Logf("observed %d IPv4 handoffs of protocol %d; echo error: %v", calls.Load(), mode.protocol, err)
					if calls.Load() < 1 {
						t.Fatal("native engine never passed the selected socket to protect_path")
					}
					if allow && (err != nil || string(echoed[:]) != nonce) {
						t.Fatalf("selected echo: %q, %v", echoed, err)
					}
					if !allow && err == nil {
						t.Fatalf("refused socket unexpectedly yielded echo: %q", echoed)
					}
				})
			}
		})
	}
}

func stopNaiveH2Peer(t *testing.T, peer *quicFixture) {
	t.Helper()
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(peer.port))
	if err := peer.core.Stop(); err != nil {
		// The pinned Extended H2 server and its listener both close the same
		// TCP listener. Keep that exact fixture warning visible, not other errors.
		if !isOnlyClosedNaiveH2Listener(err, address) {
			t.Errorf("stop the H2 peer: %v", err)
		} else {
			t.Logf("H2 fixture reported an already-closed listener: %v", err)
		}
	}
	conn, err := net.DialTimeout("tcp4", address, time.Second)
	if conn != nil {
		_ = conn.Close()
	}
	if !errors.Is(err, unix.ECONNREFUSED) {
		t.Errorf("H2 peer socket after stop: got %v, want connection refused", err)
	}
}

func isOnlyClosedNaiveH2Listener(err error, address string) bool {
	switch wrapped := err.(type) {
	case *net.OpError:
		return wrapped.Op == "close" && wrapped.Net == "tcp" && wrapped.Addr != nil &&
			wrapped.Addr.String() == address && errors.Is(wrapped.Err, net.ErrClosed)
	case interface{ Unwrap() []error }:
		causes := wrapped.Unwrap()
		for _, cause := range causes {
			if !isOnlyClosedNaiveH2Listener(cause, address) {
				return false
			}
		}
		return len(causes) > 0
	case interface{ Unwrap() error }:
		return isOnlyClosedNaiveH2Listener(wrapped.Unwrap(), address)
	default:
		// The Product Box flattens each owner close error. Match the entire known
		// warning for this listener, never a substring of a failure.
		const message = "close *inbound.Manager: close inbound/naive[quic-fixture]: close tcp %s: %s close inbound"
		return err != nil && err.Error() == fmt.Sprintf(message, address, net.ErrClosed.Error())
	}
}

// Use the protect_path descriptor protocol rather than a replacement dialer.
func naiveProtectWitness(t *testing.T, protocol int, allow bool) (string, *atomic.Int32) {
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
	seen := new(atomic.Int32)
	done := make(chan error, 1)
	go func() {
		var firstErr error
		for {
			conn, err := listener.AcceptUnix()
			if errors.Is(err, net.ErrClosed) {
				done <- firstErr
				return
			}
			if err != nil {
				done <- errors.Join(firstErr, err)
				return
			}
			err = observeNaiveProtectSocket(conn, protocol, allow, seen)
			_ = conn.Close()
			if firstErr == nil && err != nil {
				firstErr = err
			}
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return path, seen
}

func observeNaiveProtectSocket(conn *net.UnixConn, want int, allow bool, seen *atomic.Int32) error {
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
	for _, msg := range messages {
		rights, err := unix.ParseUnixRights(&msg)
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
	fd := descriptors[0]
	got, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_PROTOCOL)
	if err != nil {
		return err
	}
	local, err := unix.Getsockname(fd)
	if err != nil {
		return err
	}
	// Cronet can probe IPv6 using a separate UDP socket even in HTTP/2 mode.
	// The selected peer here is IPv4 loopback. Deny other sockets without
	// stopping the witness, just as a refusal leaves the broker listener open.
	if _, ipv4 := local.(*unix.SockaddrInet4); got != want || !ipv4 {
		return nil
	}
	if _, err := unix.Getpeername(fd); !errors.Is(err, unix.ENOTCONN) {
		return fmt.Errorf("native did not hand off an unconnected socket: %v", err)
	}
	seen.Add(1)
	if !allow {
		// The broker refuses admission by closing without an acknowledgement.
		return nil
	}
	_, err = conn.Write([]byte{1})
	return err
}
