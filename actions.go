package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// OpenWithSystem launches path with the desktop default handler (xdg-open on Linux,
// open on macOS, cmd /c start on Windows), detached so GUI logs never corrupt the TUI.
func OpenWithSystem(path string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		openBin, err := exec.LookPath("open")
		if err != nil {
			return fmt.Errorf("open not found in PATH: %w", err)
		}
		cmd = exec.Command(openBin, path)
	case "windows":
		cmd = exec.Command("cmd", "/c", "start", "", path)
	default:
		if termuxOpen, err := exec.LookPath("termux-open"); err == nil {
			cmd = exec.Command(termuxOpen, path)
		} else {
			xdgOpen, err := exec.LookPath("xdg-open")
			if err != nil {
				return fmt.Errorf("xdg-open/termux-open not found in PATH: %w", err)
			}
			cmd = exec.Command(xdgOpen, path)
		}
	}

	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	setDetachedSession(cmd)

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to open %q: %w", path, err)
	}

	go func() {
		_ = cmd.Wait()
	}()
	return nil
}

// CopyToClipboard writes text to the system clipboard without hanging on
// background clipboard daemons (wl-copy / xclip / xsel / pbcopy / clip).
// Falls back to OSC 52 over /dev/tty when no graphical clipboard backend is available.
func CopyToClipboard(text string) error {
	if text == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	switch runtime.GOOS {
	case "darwin":
		if pbcopy, err := exec.LookPath("pbcopy"); err == nil {
			return pipeClipboardCmd(ctx, pbcopy, nil, text)
		}
	case "windows":
		if clip, err := exec.LookPath("clip"); err == nil {
			return pipeClipboardCmd(ctx, clip, nil, text)
		}
	default:
		if termuxClip, err := exec.LookPath("termux-clipboard-set"); err == nil {
			return pipeClipboardCmd(ctx, termuxClip, nil, text)
		}
		if os.Getenv("WAYLAND_DISPLAY") != "" {
			if wlCopy, err := exec.LookPath("wl-copy"); err == nil {
				cmd := exec.CommandContext(ctx, wlCopy, "--", text)
				cmd.Stdin = nil
				cmd.Stdout = nil
				cmd.Stderr = nil
				if err := cmd.Run(); err != nil {
					return fmt.Errorf("wl-copy failed: %w", err)
				}
				return nil
			}
		}

		if os.Getenv("DISPLAY") != "" {
			if xclip, err := exec.LookPath("xclip"); err == nil {
				return pipeClipboardCmd(ctx, xclip, []string{"-selection", "clipboard", "-in"}, text)
			}
			if xsel, err := exec.LookPath("xsel"); err == nil {
				return pipeClipboardCmd(ctx, xsel, []string{"--clipboard", "--input"}, text)
			}
		}
	}

	tty, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0)
	if err != nil {
		return fmt.Errorf("no clipboard backend available (and cannot open /dev/tty: %w)", err)
	}
	defer tty.Close()

	encoded := base64.StdEncoding.EncodeToString([]byte(text))
	if _, err := fmt.Fprintf(tty, "\x1b]52;c;%s\x07", encoded); err != nil {
		return fmt.Errorf("OSC 52 clipboard write failed: %w", err)
	}
	return nil
}

func pipeClipboardCmd(ctx context.Context, prog string, args []string, text string) error {
	cmd := exec.CommandContext(ctx, prog, args...)
	cmd.Stdin = strings.NewReader(text)
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s failed: %w", prog, err)
	}
	return nil
}

// FormatHumanSize formats byte counts into compact human-readable strings
// for footer metadata display.
func FormatHumanSize(size int64) string {
	if size < 0 {
		return "0 B"
	}
	const unit = 1024
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}
	units := []string{"KB", "MB", "GB", "TB"}
	val := float64(size) / unit
	idx := 0
	for val >= unit && idx < len(units)-1 {
		val /= unit
		idx++
	}
	if val >= 10 {
		return fmt.Sprintf("%.0f %s", val, units[idx])
	}
	return fmt.Sprintf("%.1f %s", val, units[idx])
}

// WriteDestFile writes dir to the path specified by NV_DEST_FILE (if set)
// so parent shell wrappers can cd into the selected directory on exit.
func WriteDestFile(dir string) error {
	destFile := os.Getenv("NV_DEST_FILE")
	if destFile == "" {
		return nil
	}
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("cannot stat destination directory %q: %w", dir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("destination %q is not a directory", dir)
	}
	if err := os.WriteFile(destFile, []byte(dir+"\n"), 0o600); err != nil {
		return fmt.Errorf("failed to write NV_DEST_FILE %q: %w", destFile, err)
	}
	return nil
}
