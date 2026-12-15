// runtime-log installs output pipes and execs the business process without
// changing its PID. A separate receiver owns bounded storage and exits at EOF.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/addp/common/runtimelog"
	"github.com/google/uuid"
	"golang.org/x/sys/unix"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	if len(os.Args) < 2 {
		return fmt.Errorf("usage: runtime-log launch|capture --module name --role role -- command")
	}
	mode := os.Args[1]
	if mode == "observe" {
		return observe()
	}
	if mode == "probe" {
		return probe()
	}
	f := flag.NewFlagSet(mode, flag.ContinueOnError)
	module := f.String("module", "", "module")
	role := f.String("role", "backend", "role")
	if err := f.Parse(os.Args[2:]); err != nil {
		return err
	}
	id := os.Getenv("ADDP_PROCESS_INSTANCE_ID")
	if mode == "launch" {
		id = uuid.NewString()
		if err := os.Setenv("ADDP_PROCESS_INSTANCE_ID", id); err != nil {
			return err
		}
	}
	if mode == "prune" {
		id = "housekeeper"
		*module = "housekeeper"
		*role = "backend"
	}
	o, err := runtimelog.FromEnvironment(*module, *role, id)
	if err != nil {
		return err
	}
	if mode == "prune" {
		ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
		defer cancel()
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			_ = runtimelog.Prune(o)
			select {
			case <-ctx.Done():
				return nil
			case <-ticker.C:
			}
		}
	}
	if mode == "capture" {
		if err := o.LoadReceiverRules(os.Stdin); err != nil {
			return err
		}
		os.Stdin.Close()
		out := os.NewFile(3, "stdout-pipe")
		stderr := os.NewFile(4, "stderr-pipe")
		defer out.Close()
		defer stderr.Close()
		return runtimelog.Capture(o, out, stderr)
	}
	if mode != "launch" || len(f.Args()) == 0 {
		return fmt.Errorf("invalid launch command")
	}
	program, err := exec.LookPath(f.Args()[0])
	if err != nil {
		return err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		return err
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	capture := exec.Command(self, "capture", "--module", *module, "--role", *role)
	capture.ExtraFiles = []*os.File{outR, errR}
	capture.Stderr = os.Stderr
	// The receiver only needs the validated log settings. In particular, do
	// not inherit service credentials or pass through whole variable prefixes.
	capture.Env = []string{
		"ADDP_PROCESS_INSTANCE_ID=" + o.InstanceID,
		"ADDP_HOST_NODE_NAME=" + o.Node,
		"ADDP_RUNTIME_LOG_ROOT=" + o.Root,
		fmt.Sprintf("ADDP_RUNTIME_LOG_SEGMENT_BYTES=%d", o.SegmentBytes),
		fmt.Sprintf("ADDP_RUNTIME_LOG_INSTANCE_BYTES=%d", o.InstanceBytes),
		fmt.Sprintf("ADDP_RUNTIME_LOG_NODE_BYTES=%d", o.NodeBytes),
		fmt.Sprintf("ADDP_RUNTIME_LOG_SOURCE_HOURS=%d", o.SourceAge/time.Hour),
	}
	credential, err := receiverCredential(o.Root, os.Geteuid())
	if err != nil {
		return err
	}
	if credential != nil {
		capture.SysProcAttr = &syscall.SysProcAttr{Credential: credential}
	}
	rules, err := capture.StdinPipe()
	if err != nil {
		return err
	}
	if err = capture.Start(); err != nil {
		return err
	}
	err = runtimelog.WriteReceiverRules(rules)
	rules.Close()
	if err != nil {
		return err
	}
	outR.Close()
	errR.Close()
	if err = unix.Dup2(int(outW.Fd()), 1); err != nil {
		return err
	}
	if err = unix.Dup2(int(errW.Fd()), 2); err != nil {
		return err
	}
	outW.Close()
	errW.Close()
	// A dead receiver must not terminate the business process through the
	// default SIGPIPE action. Writers may still receive EPIPE; logging is best effort.
	signal.Ignore(syscall.SIGPIPE)
	return syscall.Exec(program, f.Args(), os.Environ())
}

// Only the independent receiver adopts the controlled source directory owner.
// The business process keeps its UID, PID, exit status and signal behavior.
func receiverCredential(root string, effectiveUID int) (*syscall.Credential, error) {
	if effectiveUID != 0 {
		return nil, nil
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, fmt.Errorf("prepare runtime log source directory: %w", err)
	}
	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("inspect runtime log source owner: %w", err)
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, fmt.Errorf("runtime log source owner is unavailable")
	}
	return &syscall.Credential{Uid: owner.Uid, Gid: owner.Gid}, nil
}

func probe() error {
	o, err := runtimelog.FromEnvironment("runtime-probe", "backend", uuid.NewString())
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	probe := runtimelog.NewProbeReceiver(o)
	defer probe.Close()
	_, _, system, err := observerClients(o.Node)
	if err != nil {
		return err
	}
	delay, err := probe.Probe(ctx, system.ConfirmLogProbe)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"observed_at": time.Now().UTC(), "probe_delivered": true, "delay_ms": delay.Milliseconds()})
}
