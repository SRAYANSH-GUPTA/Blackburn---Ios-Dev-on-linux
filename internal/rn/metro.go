package rn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"blackburn/internal/config"
)

type MetroState struct {
	PID, TunnelPID, Port     int
	Flavor, ProjectDir, Host string
	StartedAt                time.Time
	LogFile, TunnelLog       string
}
type MetroManager struct {
	StateDir     string
	ProcessAlive func(int) bool
	Probe        func(context.Context, string) bool
	StartProc    func(string, []string, string, []string) (int, error)
	StopProc     func(int) error
}

func StartCommand(info ProjectInfo, port int, expoGo, resetCache bool) []string {
	if port == 0 {
		port = 8101
	}
	if info.Flavor == "bare-rn" {
		a := []string{"npx", "react-native", "start", "--host", "127.0.0.1", "--port", strconv.Itoa(port)}
		if resetCache {
			a = append(a, "--reset-cache")
		}
		return a
	}
	a := []string{"npx", "expo", "start", "--localhost", "--port", strconv.Itoa(port)}
	if expoGo {
		a = append(a, "--go")
	}
	if resetCache {
		a = append(a, "--clear")
	}
	return a
}
func TunnelCommand(host string, port int) []string {
	return []string{"ssh", "-N", "-o", "BatchMode=yes", "-o", "ExitOnForwardFailure=yes", "-o", "ServerAliveInterval=30", "-o", "ControlMaster=no", "-R", fmt.Sprintf("127.0.0.1:%d:127.0.0.1:%d", port, port), host}
}
func validHost(host string) bool {
	return host != "" && !strings.HasPrefix(host, "-") && !strings.ContainsAny(host, " \r\n\t")
}
func (m MetroManager) defaults() MetroManager {
	if m.StateDir == "" {
		m.StateDir = filepath.Join(config.Base("XDG_STATE_HOME", ".local/state"), "blackburn")
	}
	if m.ProcessAlive == nil {
		m.ProcessAlive = func(pid int) bool { return pid > 0 && syscall.Kill(pid, 0) == nil }
	}
	if m.Probe == nil {
		m.Probe = func(ctx context.Context, url string) bool {
			ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			req, e := http.NewRequestWithContext(ctx, "GET", url, nil)
			if e != nil {
				return false
			}
			r, e := http.DefaultClient.Do(req)
			if e != nil {
				return false
			}
			defer r.Body.Close()
			b, e := io.ReadAll(io.LimitReader(r.Body, 4096))
			return e == nil && r.StatusCode == 200 && strings.Contains(string(b), "packager-status:running")
		}
	}
	if m.StartProc == nil {
		m.StartProc = func(dir string, env []string, log string, args []string) (int, error) {
			f, e := os.OpenFile(log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
			if e != nil {
				return 0, e
			}
			defer f.Close()
			c := exec.Command(args[0], args[1:]...)
			c.Dir = dir
			c.Env = append(os.Environ(), env...)
			c.Stdout = f
			c.Stderr = f
			c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			if e = c.Start(); e != nil {
				return 0, e
			}
			go func() { _ = c.Wait() }()
			return c.Process.Pid, nil
		}
	}
	if m.StopProc == nil {
		m.StopProc = func(pid int) error {
			if pid <= 0 {
				return nil
			}
			e := syscall.Kill(-pid, syscall.SIGTERM)
			if errors.Is(e, syscall.ESRCH) {
				return nil
			}
			return e
		}
	}
	return m
}
func (m MetroManager) statePath(info ProjectInfo) string {
	return filepath.Join(m.StateDir, "rn", projectKey(info.Dir), "metro.json")
}
func (m MetroManager) Status(ctx context.Context, info ProjectInfo) (MetroState, error) {
	m = m.defaults()
	var s MetroState
	b, e := os.ReadFile(m.statePath(info))
	if e != nil {
		return s, e
	}
	if e = json.Unmarshal(b, &s); e != nil {
		return s, e
	}
	if !m.ProcessAlive(s.PID) || !m.ProcessAlive(s.TunnelPID) || !m.Probe(ctx, fmt.Sprintf("http://127.0.0.1:%d/status", s.Port)) {
		return s, errors.New("Metro or SSH tunnel is not running")
	}
	return s, nil
}
func (m MetroManager) Stop(ctx context.Context, info ProjectInfo) error {
	m = m.defaults()
	path := m.statePath(info)
	b, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	var s MetroState
	if e = json.Unmarshal(b, &s); e != nil {
		return e
	}
	var errs []error
	for _, pid := range []int{s.TunnelPID, s.PID} {
		if m.ProcessAlive(pid) {
			if e = m.StopProc(pid); e != nil {
				errs = append(errs, e)
			}
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return os.Remove(path)
}
func (m MetroManager) Start(ctx context.Context, info ProjectInfo, host string, port int, expoGo, resetCache bool) (MetroState, error) {
	m = m.defaults()
	var s MetroState
	if expoGo && info.Flavor == "bare-rn" {
		return s, errors.New("Expo Go requires an Expo project; bare React Native needs a native build")
	}
	if !validHost(host) {
		return s, errors.New("invalid SSH host")
	}
	if port == 0 {
		port = 8101
	}
	if port < 1 || port > 65535 {
		return s, errors.New("invalid Metro port")
	}
	if old, e := m.Status(ctx, info); e == nil && old.Port == port && old.Host == host && !resetCache {
		return old, nil
	}
	if e := m.Stop(ctx, info); e != nil {
		return s, e
	}
	path := m.statePath(info)
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return s, e
	}
	s = MetroState{Port: port, Flavor: info.Flavor, ProjectDir: info.Dir, Host: host, StartedAt: time.Now(), LogFile: filepath.Join(filepath.Dir(path), "metro.log"), TunnelLog: filepath.Join(filepath.Dir(path), "tunnel.log")}
	var e error
	s.PID, e = m.StartProc(info.Dir, []string{"EXPO_NO_TELEMETRY=1"}, s.LogFile, StartCommand(info, port, expoGo, resetCache))
	if e != nil {
		return s, e
	}
	cleanup := func() {
		_ = m.StopProc(s.PID)
		if s.TunnelPID > 0 {
			_ = m.StopProc(s.TunnelPID)
		}
	}
	ready, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	for !m.Probe(ready, fmt.Sprintf("http://127.0.0.1:%d/status", port)) {
		if !m.ProcessAlive(s.PID) {
			cleanup()
			return s, errors.New("Metro exited before becoming ready")
		}
		select {
		case <-ready.Done():
			cleanup()
			return s, ready.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	s.TunnelPID, e = m.StartProc(info.Dir, nil, s.TunnelLog, TunnelCommand(host, port))
	if e != nil {
		cleanup()
		return s, e
	}
	b, e := json.Marshal(s)
	if e == nil {
		e = config.Atomic(path, b)
	}
	if e != nil {
		cleanup()
	}
	return s, e
}
