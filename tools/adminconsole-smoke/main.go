package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin/console"
)

const (
	operatorID       = "ada"
	operatorPassword = "browser smoke password 1"
	playerEmail      = "player@example.com"
	playerPassword   = "player password 1"
)

type endpoints struct {
	Accounts    string `json:"accounts"`
	Cloudsave   string `json:"cloudsave"`
	Leaderboard string `json:"leaderboard"`
	Player      string `json:"player"`
	PID         int    `json:"pid"`
}

type daemonProcess struct {
	name string
	cmd  *exec.Cmd
	done chan struct{}
	err  error
}

type stack struct {
	dir       string
	daemons   []*daemonProcess
	endpoints endpoints
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go watchStdin(cancel)

	st, err := startStack(ctx, os.Getenv("ADMIN_SMOKE_BIN_DIR"))
	if err != nil {
		log.Fatal(err)
	}
	defer st.stop()

	data, err := json.Marshal(st.endpoints)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(data))

	daemonErr := make(chan error, len(st.daemons))
	for _, d := range st.daemons {
		go func(d *daemonProcess) {
			<-d.done
			daemonErr <- fmt.Errorf("%s exited unexpectedly: %w", d.name, d.err)
		}(d)
	}

	select {
	case <-ctx.Done():
	case err := <-daemonErr:
		log.Print(err)
		st.stop()
		os.Exit(1)
	}
}

// watchStdin cancels the stack when the parent closes stdin (when stdin is a pipe).
func watchStdin(cancel context.CancelFunc) {
	info, err := os.Stdin.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice != 0 {
		return
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
	cancel()
}

func startStack(ctx context.Context, binDir string) (*stack, error) {
	dir, err := os.MkdirTemp("", "nsgo-admin-smoke-")
	if err != nil {
		return nil, err
	}
	st := &stack{dir: dir}
	ok := false
	defer func() {
		if !ok {
			st.stop()
		}
	}()

	bins, err := ensureBinaries(ctx, dir, binDir)
	if err != nil {
		return nil, err
	}

	ports, err := reservePorts(6)
	if err != nil {
		return nil, err
	}
	accountsPlayerAddr := fmt.Sprintf("127.0.0.1:%d", ports[0])
	accountsAdminAddr := fmt.Sprintf("127.0.0.1:%d", ports[1])
	cloudsavePlayerAddr := fmt.Sprintf("127.0.0.1:%d", ports[2])
	cloudsaveAdminAddr := fmt.Sprintf("127.0.0.1:%d", ports[3])
	leaderboardPlayerAddr := fmt.Sprintf("127.0.0.1:%d", ports[4])
	leaderboardAdminAddr := fmt.Sprintf("127.0.0.1:%d", ports[5])

	accountsOrigin := fmt.Sprintf("http://accounts.admin.localhost:%d", ports[1])
	cloudsaveOrigin := fmt.Sprintf("http://cloudsave.admin.localhost:%d", ports[3])
	leaderboardOrigin := fmt.Sprintf("http://leaderboard.admin.localhost:%d", ports[5])

	if err := writeOperators(filepath.Join(dir, "operators.yaml")); err != nil {
		return nil, err
	}
	if err := writeConsoleConfig(filepath.Join(dir, "console.yaml"), cloudsaveOrigin, leaderboardOrigin); err != nil {
		return nil, err
	}

	accountsCfg := filepath.Join(dir, "accounts.yaml")
	keyPath := filepath.Join(dir, "key.pem")
	keySetPath := filepath.Join(dir, "keys.yaml")
	if err := runCommand(ctx, bins["accountsd"], "init", "-config", accountsCfg, "-issuer", "https://accounts.example.com", "-audience", "my-game"); err != nil {
		return nil, err
	}
	if err := runCommand(ctx, bins["accountsd"], "genkey", "-config", accountsCfg, "-key", keyPath, "-keyset", keySetPath); err != nil {
		return nil, err
	}
	if err := appendFile(accountsCfg, fmt.Sprintf(
		"admin:\n  addr: %s\n  operators: operators.yaml\n  audit: audit-accounts\n  console: console.yaml\n",
		accountsAdminAddr,
	)); err != nil {
		return nil, err
	}

	cloudsaveCfg := filepath.Join(dir, "cloudsave.yaml")
	if err := runCommand(ctx, bins["cloudsaved"], "init", "-config", cloudsaveCfg); err != nil {
		return nil, err
	}
	if err := appendFile(cloudsaveCfg, fmt.Sprintf(
		"admin:\n  addr: %s\n  operators: operators.yaml\n  audit: audit-cloudsave\n  allowedOrigins:\n    - %s\n",
		cloudsaveAdminAddr, accountsOrigin,
	)); err != nil {
		return nil, err
	}

	leaderboardCfg := filepath.Join(dir, "leaderboards.yaml")
	if err := runCommand(ctx, bins["leaderboardd"], "init", "-config", leaderboardCfg); err != nil {
		return nil, err
	}
	if err := appendFile(leaderboardCfg, fmt.Sprintf(
		"admin:\n  addr: %s\n  operators: operators.yaml\n  audit: audit-leaderboard\n  allowedOrigins:\n    - %s\n",
		leaderboardAdminAddr, accountsOrigin,
	)); err != nil {
		return nil, err
	}

	specs := []struct {
		name  string
		bin   string
		args  []string
		addrs []string
	}{
		{
			name: "accountsd",
			bin:  bins["accountsd"],
			args: []string{
				"serve",
				"-config", accountsCfg,
				"-key", keyPath,
				"-keyset", keySetPath,
				"-sqlite", filepath.Join(dir, "accounts.db"),
				"-addr", accountsPlayerAddr,
			},
			addrs: []string{accountsPlayerAddr, accountsAdminAddr},
		},
		{
			name: "cloudsaved",
			bin:  bins["cloudsaved"],
			args: []string{
				"serve",
				"-config", cloudsaveCfg,
				"-keyset", keySetPath,
				"-sqlite", filepath.Join(dir, "cloudsave.db"),
				"-addr", cloudsavePlayerAddr,
			},
			addrs: []string{cloudsavePlayerAddr, cloudsaveAdminAddr},
		},
		{
			name: "leaderboardd",
			bin:  bins["leaderboardd"],
			args: []string{
				"serve",
				"-config", leaderboardCfg,
				"-keyset", keySetPath,
				"-sqlite", filepath.Join(dir, "leaderboard.db"),
				"-addr", leaderboardPlayerAddr,
			},
			addrs: []string{leaderboardPlayerAddr, leaderboardAdminAddr},
		},
	}

	for _, spec := range specs {
		proc, err := startDaemon(spec.name, spec.bin, spec.args)
		if err != nil {
			return nil, err
		}
		st.daemons = append(st.daemons, proc)
		for _, addr := range spec.addrs {
			if err := waitForTCP(ctx, addr, proc); err != nil {
				return nil, fmt.Errorf("%s did not listen on %s: %w", spec.name, addr, err)
			}
		}
	}

	playerID, err := seedData(ctx, "http://"+accountsPlayerAddr, "http://"+cloudsavePlayerAddr, "http://"+leaderboardPlayerAddr)
	if err != nil {
		return nil, err
	}

	st.endpoints = endpoints{
		Accounts:    accountsOrigin,
		Cloudsave:   cloudsaveOrigin,
		Leaderboard: leaderboardOrigin,
		Player:      playerID,
		PID:         os.Getpid(),
	}
	ok = true
	return st, nil
}

func (s *stack) stop() {
	for _, d := range s.daemons {
		stopDaemon(d)
	}
	s.daemons = nil
	if s.dir != "" {
		dir := s.dir
		s.dir = ""
		for range 20 {
			err := os.RemoveAll(dir)
			if err == nil || os.IsNotExist(err) {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
}

func ensureBinaries(ctx context.Context, workDir, binDir string) (map[string]string, error) {
	names := []string{"accountsd", "cloudsaved", "leaderboardd"}
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	if binDir != "" {
		bins := make(map[string]string, len(names))
		for _, name := range names {
			p := filepath.Join(binDir, name+ext)
			if _, err := os.Stat(p); err != nil {
				return nil, fmt.Errorf("missing prebuilt %s in %s: %w", name, binDir, err)
			}
			bins[name] = p
		}
		return bins, nil
	}
	outDir := filepath.Join(workDir, "bin")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, err
	}
	repoRoot, err := findRepoRoot()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "go", "build", "-o", outDir+string(filepath.Separator),
		"./apps/accountsd", "./apps/cloudsaved", "./apps/leaderboardd")
	cmd.Dir = repoRoot
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("build service daemons: %w", err)
	}
	bins := make(map[string]string, len(names))
	for _, name := range names {
		bins[name] = filepath.Join(outDir, name+ext)
	}
	return bins, nil
}

func findRepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "apps", "accountsd", "main.go")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("could not find repository root containing apps/accountsd/main.go")
		}
		dir = parent
	}
}

func reservePorts(count int) ([]int, error) {
	listeners := make([]net.Listener, 0, count)
	ports := make([]int, 0, count)
	defer func() {
		for _, l := range listeners {
			_ = l.Close()
		}
	}()
	for range count {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		listeners = append(listeners, l)
		_, portText, err := net.SplitHostPort(l.Addr().String())
		if err != nil {
			return nil, err
		}
		port, err := strconv.Atoi(portText)
		if err != nil {
			return nil, err
		}
		ports = append(ports, port)
	}
	return ports, nil
}

func writeOperators(path string) error {
	hash, err := admin.HashPassword(operatorPassword, rand.Reader)
	if err != nil {
		return err
	}
	content := fmt.Sprintf("version: 1\noperators:\n  - id: %s\n    role: owner\n    password: %s\n", operatorID, hash)
	return os.WriteFile(path, []byte(content), 0o600)
}

func writeConsoleConfig(path, cloudsaveOrigin, leaderboardOrigin string) error {
	cfg := &console.Config{
		Version: console.Version,
		Title:   "Browser smoke",
		Services: console.Services{
			Cloudsave:   cloudsaveOrigin,
			Leaderboard: leaderboardOrigin,
		},
	}
	data, err := cfg.Marshal()
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func runCommand(ctx context.Context, bin string, args ...string) error {
	cmd := exec.CommandContext(ctx, bin, args...)
	var stderr bytes.Buffer
	cmd.Stdout = io.Discard
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w: %s", filepath.Base(bin), strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func appendFile(path, suffix string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(suffix)
	return errors.Join(err, f.Close())
}

func startDaemon(name, bin string, args []string) (*daemonProcess, error) {
	cmd := exec.Command(bin, args...)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", name, err)
	}
	proc := &daemonProcess{name: name, cmd: cmd, done: make(chan struct{})}
	go func() {
		proc.err = cmd.Wait()
		close(proc.done)
	}()
	return proc, nil
}

func stopDaemon(d *daemonProcess) {
	if d == nil || d.cmd == nil || d.cmd.Process == nil {
		return
	}
	select {
	case <-d.done:
		return
	default:
	}
	if err := d.cmd.Process.Signal(syscall.SIGTERM); err == nil {
		select {
		case <-d.done:
			return
		case <-time.After(5 * time.Second):
		}
	}
	_ = d.cmd.Process.Kill()
	<-d.done
}

func waitForTCP(ctx context.Context, addr string, proc *daemonProcess) error {
	deadline := time.Now().Add(15 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		select {
		case <-proc.done:
			return fmt.Errorf("exited early: %w", proc.err)
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for %s: %w", addr, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func seedData(ctx context.Context, accountsBase, cloudsaveBase, leaderboardBase string) (string, error) {
	client := &http.Client{Timeout: 10 * time.Second}

	var creds struct {
		Account string `json:"account"`
		Session string `json:"session"`
	}
	if err := doJSON(ctx, client, http.MethodPost, accountsBase+"/v1/register", "", map[string]string{
		"email":    playerEmail,
		"password": playerPassword,
	}, &creds); err != nil {
		return "", fmt.Errorf("register player: %w", err)
	}

	var saveCreds struct {
		Token string `json:"token"`
	}
	if err := doJSON(ctx, client, http.MethodPost, accountsBase+"/v1/refresh", "", map[string]string{
		"session":  creds.Session,
		"audience": "cloudsave",
	}, &saveCreds); err != nil {
		return "", fmt.Errorf("refresh cloudsave token: %w", err)
	}
	for _, payload := range []string{"level one", "level two"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, cloudsaveBase+"/v1/saves/main", strings.NewReader(payload))
		if err != nil {
			return "", err
		}
		req.Header.Set("Authorization", "Bearer "+saveCreds.Token)
		resp, err := client.Do(req)
		if err != nil {
			return "", fmt.Errorf("seed cloudsave: %w", err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("seed cloudsave: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		}
	}

	var boardCreds struct {
		Token string `json:"token"`
	}
	if err := doJSON(ctx, client, http.MethodPost, accountsBase+"/v1/refresh", "", map[string]string{
		"session":  creds.Session,
		"audience": "leaderboard",
	}, &boardCreds); err != nil {
		return "", fmt.Errorf("refresh leaderboard token: %w", err)
	}
	if err := doJSON(ctx, client, http.MethodPost, leaderboardBase+"/v1/boards/high-score/scores", boardCreds.Token, map[string]any{
		"score": 4200,
	}, nil); err != nil {
		return "", fmt.Errorf("seed leaderboard score: %w", err)
	}

	return creds.Account, nil
}

func doJSON(ctx context.Context, client *http.Client, method, url, bearer string, reqBody, respBody any) error {
	var body io.Reader
	if reqBody != nil {
		data, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return err
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	data, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	if respBody != nil {
		if err := json.Unmarshal(data, respBody); err != nil {
			return err
		}
	}
	return nil
}
