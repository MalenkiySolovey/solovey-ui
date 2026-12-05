//go:build linux && !minimal

package privilegedbroker

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"

	"github.com/AviaryDevs/solovey-ui/internal/zapretactivation"
	"golang.org/x/sys/unix"
)

const zapretSocketRoot = zapretactivation.SocketRoot

var errZapretSocketAncestry = errors.New("socket directory for Zapret has unsafe ancestry")

func zapretSocketPath(root, generation string) string {
	return filepath.Join(root, "z-"+generation)
}

func bindZapretSocketBatch(ctx context.Context, root string, gid uint32, grants []ZapretSocketGrant) ([]*standaloneSocket, error) {
	endpoints := make([]*standaloneSocket, 0, len(grants))
	for i, grant := range grants {
		endpoint, err := bindZapretSocket(ctx, root, gid, grant.Generation, grant.procd)
		if err != nil {
			err = fmt.Errorf("cannot publish Zapret socket %d: %w", i+1, err)
			for _, bound := range endpoints {
				err = errors.Join(err, bound.close())
			}
			return nil, err
		}
		endpoints = append(endpoints, endpoint)
	}
	return endpoints, nil
}

// bindZapretSocket only creates a fresh endpoint. A previous Direct config
// may still refer to an existing path, including a path with no live owner.
func bindZapretSocket(ctx context.Context, root string, gid uint32, generation string, procd bool) (*standaloneSocket, error) {
	return bindZapretEndpoint(ctx, root, gid, "z-", generation, procd)
}

func bindZapretEndpoint(ctx context.Context, root string, gid uint32, prefix, generation string, procd bool) (*standaloneSocket, error) {
	if gid == 0 || (prefix != "z-" && prefix != "t-") || !digestPattern.MatchString(generation) || !canonicalStandaloneRoot(root) {
		return nil, errZapretSocket
	}
	if err := verifyZapretSocketAncestry(root, procd); err != nil {
		return nil, err
	}
	if err := verifyStandaloneDirectory(root, gid); err != nil {
		return nil, err
	}
	path := filepath.Join(root, prefix+generation)
	if len(path) >= len(unix.RawSockaddrUnix{}.Path) {
		return nil, errors.New("socket path for Zapret exceeds the Unix address limit")
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("socket generation path for Zapret is not vacant")
	}
	config := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) error {
		// A client may write immediately after connect, before AcceptUnix.
		var err error
		controlErr := raw.Control(func(fd uintptr) {
			err = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_PASSCRED, 1)
		})
		return errors.Join(controlErr, err)
	}}
	listener, err := config.Listen(ctx, "unix", path)
	if err != nil {
		return nil, fmt.Errorf("bind Zapret admission socket: %w", err)
	}
	return claimBoundBrokerSocket(RolePanel, listener.(*net.UnixListener), path, gid)
}

func verifyZapretSocketAncestry(root string, procd bool) error {
	parent := filepath.Dir(root)
	var stickyAncestor string
	if procd && root == zapretSocketRoot && zapretRuntimeLink("/run", "/var/run") {
		// Keep the OpenWrt runtime label. The exact base-files alias backs
		// it with /tmp/run; sticky /tmp protects its root-owned run entry.
		if !zapretRuntimeLink("/var", "tmp") {
			return errZapretSocketAncestry
		}
		parent = filepath.Join("/tmp", parent)
		stickyAncestor = "/tmp"
	}
	for dir := parent; ; dir = filepath.Dir(dir) {
		var st unix.Stat_t
		if err := unix.Lstat(dir, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != 0 {
			return errZapretSocketAncestry
		}
		if dir == stickyAncestor {
			if st.Mode&0o7777 != 0o1777 {
				return errZapretSocketAncestry
			}
		} else if st.Mode&0o022 != 0 {
			return errZapretSocketAncestry
		}
		if dir == "/" {
			return nil
		}
	}
}

func zapretRuntimeLink(path, want string) bool {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFLNK || st.Uid != 0 {
		return false
	}
	target, err := os.Readlink(path)
	return err == nil && target == want
}
