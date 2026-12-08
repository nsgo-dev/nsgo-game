//go:build !js && !wasm

package launcher

import (
	"bufio"
	"fmt"
	"io"
	"os/exec"
	"sync"
)

type managedProc struct {
	cmd     *exec.Cmd
	stopped bool
}

type processManager struct {
	mu    sync.Mutex
	procs map[string]*managedProc
}

func newProcessManager() *processManager {
	return &processManager{procs: map[string]*managedProc{}}
}

func (pm *processManager) Start(id string, cmd *exec.Cmd, logf func(LogLevel, string), onExit func(error)) error {
	if pm == nil {
		return fmt.Errorf("process manager unavailable")
	}
	pm.mu.Lock()
	if existing, ok := pm.procs[id]; ok && existing != nil {
		pm.mu.Unlock()
		return fmt.Errorf("process %s is already running", id)
	}
	pm.mu.Unlock()

	configureProcessGroup(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}

	mp := &managedProc{cmd: cmd}
	pm.mu.Lock()
	pm.procs[id] = mp
	pm.mu.Unlock()

	var wg sync.WaitGroup
	scan := func(r io.Reader, lvl LogLevel) {
		defer wg.Done()
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			if logf != nil {
				logf(lvl, sc.Text())
			}
		}
	}
	wg.Add(2)
	go scan(stdout, LogInfo)
	go scan(stderr, LogError)

	go func() {
		wg.Wait()
		waitErr := cmd.Wait()
		pm.mu.Lock()
		wasStopped := mp.stopped
		if cur, ok := pm.procs[id]; ok && cur == mp {
			delete(pm.procs, id)
		}
		pm.mu.Unlock()
		if onExit != nil {
			if wasStopped {
				onExit(nil)
			} else {
				onExit(waitErr)
			}
		}
	}()
	return nil
}

func (pm *processManager) Stop(id string) error {
	if pm == nil {
		return nil
	}
	pm.mu.Lock()
	mp, ok := pm.procs[id]
	if !ok || mp == nil {
		pm.mu.Unlock()
		return nil
	}
	mp.stopped = true
	cmd := mp.cmd
	pm.mu.Unlock()
	return terminateProcessGroup(cmd)
}

func (pm *processManager) Running(id string) bool {
	if pm == nil {
		return false
	}
	pm.mu.Lock()
	defer pm.mu.Unlock()
	_, ok := pm.procs[id]
	return ok
}

func (pm *processManager) StopAll() {
	if pm == nil {
		return
	}
	pm.mu.Lock()
	cmds := make([]*exec.Cmd, 0, len(pm.procs))
	for _, mp := range pm.procs {
		if mp != nil {
			mp.stopped = true
			cmds = append(cmds, mp.cmd)
		}
	}
	pm.mu.Unlock()
	for _, cmd := range cmds {
		_ = terminateProcessGroup(cmd)
	}
}
