//go:build linux && !minimal

package privilegedbroker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	zapretEngineUID = 65534
	zapretStopMode  = "--internal-stop-zapret-engine"
)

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

func launchZapretEngineProcess(cmd *exec.Cmd, retireLists func() error) (*installedZapretEngine, error) {
	type launchResult struct {
		engine *installedZapretEngine
		err    error
	}
	started := make(chan launchResult, 1)
	go func() {
		// Linux ties the parent-death signal to the creating OS thread. Set
		// credentials before arming it and keep that thread alive until Wait.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		pidfd := -1
		cmd.SysProcAttr = &syscall.SysProcAttr{
			Credential:  &syscall.Credential{Uid: zapretEngineUID, Gid: zapretEngineUID},
			AmbientCaps: []uintptr{unix.CAP_NET_ADMIN, unix.CAP_NET_RAW},
			Pdeathsig:   syscall.SIGKILL,
			PidFD:       &pidfd,
		}
		if err := cmd.Start(); err != nil {
			started <- launchResult{err: errors.Join(err, retireLists())}
			return
		}
		engine := &installedZapretEngine{process: cmd.Process, done: make(chan struct{})}
		if pidfd >= 0 {
			engine.pidfd = os.NewFile(uintptr(pidfd), "nfqws2")
		}
		started <- launchResult{engine: engine}
		engine.waitErr = cmd.Wait()
		if err := retireLists(); err != nil {
			fmt.Fprintln(os.Stderr, "installed Zapret list retirement:", err)
		}
		close(engine.done)
	}()
	result := <-started
	return result.engine, result.err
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
