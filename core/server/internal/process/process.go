package process

import (
	"fmt"
	"github.com/sagernet/sing/common/atomic"
	"os/exec"
	"sync"
	"time"
)

type Process struct {
	mu      sync.Mutex
	path    string
	args    []string
	noOut   bool
	cmd     *exec.Cmd
	done    chan struct{}
	stopped atomic.Bool
}

func NewProcess(path string, args []string, noOut bool) *Process {
	return &Process{path: path, args: args, noOut: noOut}
}

func (p *Process) Start() error {
	p.mu.Lock()
	cmd := exec.Command(p.path, p.args...)

	cmd.Stdout = &pipeLogger{prefix: "Extra Core", noOut: p.noOut}
	cmd.Stderr = &pipeLogger{prefix: "Extra Core", noOut: p.noOut}

	err := cmd.Start()
	if err != nil {
		p.mu.Unlock()
		return err
	}
	done := make(chan struct{})
	p.cmd = cmd
	p.done = done
	p.stopped.Store(false)
	p.mu.Unlock()

	go func() {
		defer close(done)
		fmt.Println(p.path, ":", "process started, waiting for it to end")
		_ = cmd.Wait()
		if !p.stopped.Load() {
			fmt.Println("Extra process exited unexpectedly")
		}
	}()
	return nil
}

func (p *Process) Stop() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.stopped.Store(true)
	cmd := p.cmd
	done := p.done
	p.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
}
