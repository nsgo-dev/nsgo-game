//go:build !js && !wasm

package launcher

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"sync"
)

var reANSI = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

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

// splitCRorLF splits scanner tokens on either '\n' or '\r' so CLI spinners and
// in-place progress updates from `nsgo dev` / `nsgo build` stream immediately.
func splitCRorLF(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		adv := i + 1
		if data[i] == '\r' && i+1 < len(data) && data[i+1] == '\n' {
			adv++
		}
		return adv, data[:i], nil
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// cleanStreamLine strips ANSI control sequences and leading braille spinner glyphs.
func cleanStreamLine(raw string) string {
	s := reANSI.ReplaceAllString(raw, "")
	s = strings.TrimSpace(s)
	s = strings.TrimLeft(s, "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")
	return strings.TrimSpace(s)
}

func classifyStreamLevel(line string, defaultLvl LogLevel) LogLevel {
	if defaultLvl != LogError {
		if strings.HasPrefix(line, "✓") {
			return LogAccent
		}
		return defaultLvl
	}
	low := strings.ToLower(line)
	switch {
	case strings.HasPrefix(line, "✓"):
		return LogAccent
	case strings.Contains(low, "error") || strings.Contains(low, "failed") || strings.Contains(low, "panic:") || strings.Contains(low, "fatal"):
		return LogError
	case strings.Contains(low, "building") || strings.Contains(low, "compiling") || strings.Contains(low, "bundling") ||
		strings.Contains(low, "signing") || strings.Contains(low, "vetting") || strings.Contains(low, "checking") ||
		strings.Contains(low, "preparing") || strings.Contains(low, "watching") || strings.Contains(low, "running") ||
		strings.Contains(low, "listening") || strings.Contains(low, "http://") || strings.Contains(low, "https://"):
		return LogInfo
	default:
		return LogError
	}
}

func streamProcessOutput(r io.Reader, defaultLvl LogLevel, logf func(LogLevel, string)) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	sc.Split(splitCRorLF)
	lastLine := ""
	for sc.Scan() {
		line := cleanStreamLine(sc.Text())
		if line == "" || line == lastLine {
			continue
		}
		lastLine = line
		if logf != nil {
			logf(classifyStreamLevel(line, defaultLvl), line)
		}
	}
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
	wg.Add(2)
	go func() {
		defer wg.Done()
		streamProcessOutput(stdout, LogInfo, logf)
	}()
	go func() {
		defer wg.Done()
		streamProcessOutput(stderr, LogError, logf)
	}()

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
	list := make([]*managedProc, 0, len(pm.procs))
	for id, mp := range pm.procs {
		if mp != nil {
			mp.stopped = true
			list = append(list, mp)
		}
		delete(pm.procs, id)
	}
	pm.mu.Unlock()
	for _, mp := range list {
		_ = terminateProcessGroup(mp.cmd)
	}
}
