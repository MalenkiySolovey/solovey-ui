//go:build linux && !minimal

package privilegedbroker

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestZapretEngineFollowsBrokerLifetime(t *testing.T) {
	const childEnv = "SOLOVEY_TEST_ENGINE_PARENT_CHILD"
	const queue = "23841"
	root := os.Getenv("SOLOVEY_TEST_ENGINE_ROOT")
	outerNamespace := os.Getenv("SOLOVEY_TEST_ZAPRET_PARENT_NETNS")
	if root == "" && outerNamespace == "" {
		t.Skip("needs the pinned engine in an isolated network namespace")
	}
	if root == "" || outerNamespace == "" {
		t.Fatal("engine lifetime fixture requires both the installed engine root and the parent network namespace")
	}
	selfNamespace, err := os.Readlink("/proc/self/ns/net")
	interfaces, ifaceErr := net.Interfaces()
	if err != nil || selfNamespace == outerNamespace || ifaceErr != nil || len(interfaces) != 1 || interfaces[0].Flags&net.FlagLoopback == 0 || os.Geteuid() != 0 {
		t.Fatal("engine lifetime fixture requires root and loopback-only isolation")
	}
	engine := filepath.Join(root, "nfqws2")
	if os.Getenv(childEnv) == "1" {
		command := exec.Command(engine, "--qnum="+queue, "--filter-l3=ipv4", "--filter-tcp=18080",
			"--lua-init=@"+filepath.Join(root, "lua/zapret-lib.lua"), "--lua-init=@"+filepath.Join(root, "lua/zapret-antidpi.lua"))
		command.Dir, command.Env = root, []string{"LANG=C", "LC_ALL=C"}
		command.Stdout, command.Stderr = os.Stderr, os.Stderr
		launched, err := launchZapretEngineProcess(t.Context(), command, func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		fmt.Printf("ENGINE_PID=%d\n", launched.process.Pid)
		<-launched.done
		t.Fatalf("engine exited before the parent: %v", launched.waitErr)
	}
	image, err := os.ReadFile(engine)
	if err != nil {
		t.Fatal(err)
	}
	withoutNote := bytes.Replace(image, []byte(".note.solovey.lifetime\x00"), []byte(".note.solovey.lifetim_\x00"), 1)
	for _, c := range []struct {
		name  string
		image []byte
		pin   string
		want  error
	}{
		{"legacy ELF with legacy profile", withoutNote, Digest(withoutNote), errZapretEngineLifetime},
		{"new ELF with legacy profile", image, Digest(withoutNote), errZapretEngineIdentity},
		{"legacy ELF with new profile", withoutNote, Digest(image), errZapretEngineIdentity},
		{"new ELF with new profile", image, Digest(image), nil},
	} {
		if err := verifyZapretEngineImage(c.image, c.pin); !errors.Is(err, c.want) {
			t.Fatalf("%s: admission got %v, want %v", c.name, err, c.want)
		}
	}
	t.Log("ENGINE_PROFILE_COMPATIBILITY=PASS (matching legacy digest refused; mixed digests refused; guarded digest accepted)")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	parent := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestZapretEngineFollowsBrokerLifetime$")
	parent.Env, parent.Stderr = append(os.Environ(), childEnv+"=1"), os.Stderr
	stdout, err := parent.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if parent.ProcessState == nil {
			_ = parent.Process.Kill()
			_ = parent.Wait()
		}
	})
	scanner := bufio.NewScanner(stdout)
	if !scanner.Scan() || !strings.HasPrefix(scanner.Text(), "ENGINE_PID=") {
		t.Fatalf("fixture parent did not start nfqws2: %q %v", scanner.Text(), scanner.Err())
	}
	pid, err := strconv.Atoi(strings.TrimPrefix(scanner.Text(), "ENGINE_PID="))
	if err != nil || pid <= 1 {
		t.Fatalf("unexpected engine PID %d: %v", pid, err)
	}
	fd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	queuePresent := func() bool {
		data, err := os.ReadFile("/proc/net/netfilter/nfnetlink_queue")
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(data), "\n") {
			if fields := strings.Fields(line); len(fields) != 0 && fields[0] == queue {
				return true
			}
		}
		return false
	}
	for deadline := time.Now().Add(3 * time.Second); !queuePresent(); {
		if time.Now().After(deadline) {
			t.Fatal("the pinned engine did not bind the test queue")
		}
		time.Sleep(20 * time.Millisecond)
	}
	actualEngine, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
	if err != nil || actualEngine != engine {
		t.Fatalf("queue appeared without the expected live executable: %q %v", actualEngine, err)
	}
	status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		t.Fatal(err)
	}
	facts := map[string]string{}
	for _, line := range strings.Split(string(status), "\n") {
		if key, value, ok := strings.Cut(line, ":"); ok {
			facts[key] = strings.Join(strings.Fields(value), " ")
		}
	}
	id := strings.TrimSpace(strings.Repeat(strconv.Itoa(zapretEngineUID)+" ", 4))
	networkCaps := fmt.Sprintf("%016x", 1<<unix.CAP_NET_ADMIN|1<<unix.CAP_NET_RAW)
	if facts["Uid"] != id || facts["Gid"] != id || facts["Groups"] != "" || facts["CapEff"] != networkCaps || facts["CapPrm"] != networkCaps || facts["NoNewPrivs"] != "1" {
		t.Fatalf("unexpected live engine credentials: uid=%q gid=%q groups=%q effective=%q permitted=%q no-new-privs=%q",
			facts["Uid"], facts["Gid"], facts["Groups"], facts["CapEff"], facts["CapPrm"], facts["NoNewPrivs"])
	}
	threadRoot := fmt.Sprintf("/proc/%d/task", pid)
	threads, err := os.ReadDir(threadRoot)
	if err != nil || len(threads) != 2 {
		t.Fatalf("expected only the engine and its liveness thread, got %d: %v", len(threads), err)
	}
	for _, thread := range threads {
		if thread.Name() == strconv.Itoa(pid) {
			continue
		}
		status, err := os.ReadFile(filepath.Join(threadRoot, thread.Name(), "status"))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range []string{"CapInh:\t0000000000000000\n", "CapPrm:\t0000000000000000\n", "CapEff:\t0000000000000000\n", "CapAmb:\t0000000000000000\n", "NoNewPrivs:\t1\n"} {
			if !strings.Contains(string(status), line) {
				t.Fatalf("liveness thread is missing %q", strings.TrimSpace(line))
			}
		}
	}
	if err := parent.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := parent.Wait(); err == nil || parent.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("expected abrupt parent exit: %v", err)
	}
	poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	if n, err := unix.Poll(poll, 3000); n != 1 || err != nil || poll[0].Revents&unix.POLLIN == 0 || queuePresent() {
		t.Fatalf("engine or queue survived parent exit: pidfd=%+v n=%d err=%v", poll[0], n, err)
	}
	t.Logf("ENGINE_PARENT_EXIT=PASS uid=%d capabilities=%s liveness_capabilities=0 queue=%s unbound", zapretEngineUID, networkCaps, queue)
}
