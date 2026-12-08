//go:build !js && !wasm

package launcher

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func defaultHooks() Hooks {
	return Hooks{
		RevealPath:    revealPathDesktop,
		OpenURL:       openURLDesktop,
		CopyClipboard: copyClipboardDesktop,
		RunDoctor:     runDoctorDesktop,
		BuildProject:  buildProjectDesktop,
		OpenEditor:    openEditorDesktop,
		RunAppDev:     runAppDevDesktop,
		RunAppCheck:   runAppCheckDesktop,
		RunKiln:       runKilnDesktop,
	}
}

func revealPathDesktop(path string) error {
	p := expandHome(path)
	if _, err := os.Stat(p); err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", p)
	case "windows":
		cmd = exec.Command("explorer", filepath.FromSlash(p))
	default:
		cmd = exec.Command("xdg-open", p)
	}
	return cmd.Start()
}

func openURLDesktop(u string) error {
	if !strings.Contains(u, "://") {
		u = "https://" + u
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	return cmd.Start()
}

func copyClipboardDesktop(text string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("pbcopy")
	case "windows":
		cmd = exec.Command("cmd", "/c", "clip")
	default:
		if _, err := exec.LookPath("wl-copy"); err == nil {
			cmd = exec.Command("wl-copy")
		} else if _, err := exec.LookPath("xclip"); err == nil {
			cmd = exec.Command("xclip", "-selection", "clipboard")
		} else {
			return nil
		}
	}
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}

func runDoctorDesktop(logf func(LogLevel, string)) error {
	cmd := exec.Command("go", "tool", "nsgo", "doctor")
	return streamCommand(cmd, logf)
}

func buildProjectDesktop(req BuildRequest, logf func(LogLevel, string)) error {
	dir := expandHome(req.ProjectDir)
	if _, err := os.Stat(dir); err != nil {
		return err
	}
	if req.RunVet {
		vet := exec.Command("go", "tool", "nsgo", "check")
		vet.Dir = dir
		if err := streamCommand(vet, logf); err != nil {
			return fmt.Errorf("nsgo check failed: %w", err)
		}
	}
	cmd := exec.Command("go", "tool", "nsgo", "build", "-target", PlatformCode(req.Target))
	cmd.Dir = dir
	return streamCommand(cmd, logf)
}

func openEditorDesktop(projectDir string) error {
	dir := expandHome(projectDir)
	if _, err := os.Stat(dir); err != nil {
		return err
	}
	cmd := exec.Command("go", "tool", "game", "editor", dir)
	cmd.Dir = dir
	return cmd.Start()
}

func runAppDevDesktop(projectDir, target string, logf func(LogLevel, string)) error {
	dir := expandHome(projectDir)
	if _, err := os.Stat(dir); err != nil {
		return err
	}
	args := []string{"tool", "nsgo", "dev"}
	if target != "" && target != "native" {
		args = append(args, "-target", target)
	}
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	return cmd.Start()
}

func runAppCheckDesktop(projectDir string, logf func(LogLevel, string)) error {
	dir := expandHome(projectDir)
	if _, err := os.Stat(dir); err != nil {
		return err
	}
	cmd := exec.Command("go", "tool", "nsgo", "check")
	cmd.Dir = dir
	return streamCommand(cmd, logf)
}

func runKilnDesktop(args []string, logf func(LogLevel, string)) error {
	bin, err := exec.LookPath("kiln")
	if err != nil {
		return err
	}
	cmd := exec.Command(bin, args...)
	return streamCommand(cmd, logf)
}

func streamCommand(cmd *exec.Cmd, logf func(LogLevel, string)) error {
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
	scan := func(r io.Reader, lvl LogLevel) {
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			if logf != nil {
				logf(lvl, sc.Text())
			}
		}
	}
	done := make(chan struct{})
	go func() {
		scan(stderr, LogError)
		close(done)
	}()
	scan(stdout, LogInfo)
	<-done
	return cmd.Wait()
}
