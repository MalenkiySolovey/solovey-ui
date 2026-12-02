//go:build linux && !minimal

package privilegedbroker

import (
	"bytes"
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	zapretEngineUID = 65534
	zapretStopMode  = "--internal-stop-zapret-engine"
	zapretGuardEnv  = "SOLOVEY_NFQ_BROKER_GUARD_FD"
)

var errZapretEngineLifetime = errors.New("installed nfqws2 requires the matching Solovey engine package with broker lifetime support")

// Check the already digest-verified executable without starting it. The real
// handshake is still required: an ELF note alone cannot authorize admission.
func hasZapretEngineLifetimeABI(image []byte) bool {
	f, err := elf.NewFile(bytes.NewReader(image))
	if err != nil {
		return false
	}
	defer f.Close()
	section := f.Section(".note.solovey.lifetime")
	if section == nil || section.Type != elf.SHT_NOTE || section.Size != 24 {
		return false
	}
	note, err := section.Data()
	return err == nil && len(note) == 24 && f.ByteOrder.Uint32(note[0:4]) == 8 &&
		f.ByteOrder.Uint32(note[4:8]) == 4 && f.ByteOrder.Uint32(note[8:12]) == 1 &&
		string(note[12:20]) == "Solovey\x00" && f.ByteOrder.Uint32(note[20:24]) == 1
}

// RunZapretEngineStop is the broker's one-shot child mode. The broker invokes
// it with the engine's credentials and a single inherited pidfd.
func RunZapretEngineStop(args []string) (bool, error) {
	if len(args) != 1 || args[0] != zapretStopMode {
		return false, nil
	}
	if os.Getuid() != zapretEngineUID || os.Geteuid() != zapretEngineUID || os.Getegid() != zapretEngineUID {
		return true, errors.New("unexpected Zapret engine stop credentials")
	}
	err := unix.PidfdSendSignal(3, unix.SIGKILL, nil, 0)
	if errors.Is(err, unix.ESRCH) {
		return true, nil
	}
	return true, err
}

type installedZapretEngine struct {
	process *os.Process
	pidfd   *os.File
	done    chan struct{}
	waitErr error // published by closing done
}

func launchZapretEngineProcess(ctx context.Context, cmd *exec.Cmd, retireLists func() error) (*installedZapretEngine, error) {
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, errors.Join(err, retireLists())
	}
	parent := os.NewFile(uintptr(fds[0]), "zapret-guard-parent")
	child := os.NewFile(uintptr(fds[1]), "zapret-guard-child")
	watch, err := net.FileConn(parent)
	_ = parent.Close()
	if err != nil {
		return nil, errors.Join(err, child.Close(), retireLists())
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(err, watch.Close(), child.Close(), retireLists())
	}
	// Only the engine inherits its socket endpoint. The broker's endpoint
	// is close-on-exec; an unexpected broker exit closes it in the kernel.
	cmd.Env = append(cmd.Env, zapretGuardEnv+"="+strconv.Itoa(3+len(cmd.ExtraFiles)))
	cmd.ExtraFiles = append(cmd.ExtraFiles, child)
	pidfd := -1
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Credential:  &syscall.Credential{Uid: zapretEngineUID, Gid: zapretEngineUID},
		AmbientCaps: []uintptr{unix.CAP_NET_ADMIN, unix.CAP_NET_RAW},
		PidFD:       &pidfd,
	}
	err = cmd.Start()
	_ = child.Close()
	if err != nil {
		return nil, errors.Join(err, watch.Close(), retireLists())
	}
	engine := &installedZapretEngine{process: cmd.Process, done: make(chan struct{})}
	if pidfd >= 0 {
		engine.pidfd = os.NewFile(uintptr(pidfd), "nfqws2")
	}
	go func() {
		engine.waitErr = cmd.Wait()
		_ = watch.Close()
		if err := retireLists(); err != nil {
			fmt.Fprintln(os.Stderr, "installed Zapret list retirement:", err)
		}
		close(engine.done)
	}()
	deadline := time.Now().Add(time.Second)
	if stop, ok := ctx.Deadline(); ok && stop.Before(deadline) {
		deadline = stop
	}
	err = watch.SetReadDeadline(deadline)
	var ack [1]byte
	if err == nil {
		_, err = io.ReadFull(watch, ack[:])
	}
	if err != nil || ack[0] != 'R' || ctx.Err() != nil {
		return nil, errors.Join(errors.New("installed nfqws2 did not confirm the broker lifetime guard"), err, ctx.Err(), watch.Close(), engine.stop())
	}
	return engine, nil
}

func (e *installedZapretEngine) stop() error {
	if e.pidfd != nil {
		defer e.pidfd.Close()
	}
	select {
	case <-e.done:
		return nil
	default:
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// A broker without CAP_KILL uses the engine's own UID and the pidfd.
	if err := e.process.Kill(); errors.Is(err, unix.EPERM) && e.pidfd != nil {
		stop := exec.Command("/proc/self/exe", zapretStopMode)
		stop.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: zapretEngineUID, Gid: zapretEngineUID}}
		stop.ExtraFiles = []*os.File{e.pidfd}
		if err := stop.Start(); err != nil {
			return fmt.Errorf("start Zapret engine retirement: %w", err)
		}
		finished := make(chan error, 1)
		go func() { finished <- stop.Wait() }()
		select {
		case err := <-finished:
			if err != nil {
				return fmt.Errorf("signal the Zapret engine via pidfd: %w", err)
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	} else if err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	select {
	case <-e.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
