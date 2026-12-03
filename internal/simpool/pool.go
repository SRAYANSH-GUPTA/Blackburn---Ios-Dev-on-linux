// Package simpool claims remote iOS simulators by checkout.
package simpool

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"blackburn/internal/config"
)

type Runner func(ctx context.Context, args, env []string) (string, error)
type ByteRunner func(ctx context.Context, args, env []string) ([]byte, error)

type Manager struct {
	Endpoint     config.Endpoint
	StateDir     string
	ProjectDir   string
	DeviceHint   string
	SimProfile   string
	KeepFrontend bool
	Env          []string
	Run          Runner
	RunBytes     ByteRunner
}

type Claim struct {
	UDID      string    `json:"udid"`
	Project   string    `json:"project"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Device struct {
	UDID        string `json:"udid"`
	Name        string `json:"name"`
	State       string `json:"state"`
	IsAvailable bool   `json:"isAvailable"`
	Runtime     string `json:"runtime"`
}

type PoolStatus struct {
	Endpoint      config.Endpoint `json:"endpoint"`
	StateDir      string          `json:"state_dir"`
	ProjectDir    string          `json:"project_dir"`
	LeasedUDID    string          `json:"leased_udid,omitempty"`
	Claims        []Claim         `json:"claims"`
	BootedDevices []Device        `json:"booted_devices"`
}

func (s PoolStatus) String() string {
	lease := s.LeasedUDID
	if lease == "" {
		lease = "none"
	}
	return fmt.Sprintf("Simulator pool %s: lease %s, %d claim(s), %d booted device(s)", s.Endpoint.SSH, lease, len(s.Claims), len(s.BootedDevices))
}

var sshTarget = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@+:\[\]-]*$`)
var validUDID = regexp.MustCompile(`^(?:[A-Fa-f0-9]{8}(?:-[A-Fa-f0-9]{4}){3}-[A-Fa-f0-9]{12}|[A-Za-z0-9][A-Za-z0-9-]*)$`)

func validateEndpoint(ep config.Endpoint) error {
	if ep.SSH == "" || strings.HasPrefix(ep.SSH, "-") || !sshTarget.MatchString(ep.SSH) {
		return fmt.Errorf("invalid SSH endpoint")
	}
	return nil
}

func validateUDID(udid string) error {
	if !validUDID.MatchString(udid) {
		return fmt.Errorf("invalid simulator UDID %q", udid)
	}
	return nil
}

func (m *Manager) validate() error {
	if err := validateEndpoint(m.Endpoint); err != nil {
		return err
	}
	if m.DeviceHint != "" {
		return validateUDID(m.DeviceHint)
	}
	return nil
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }

func shell(args ...string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = quote(arg)
	}
	return strings.Join(quoted, " ")
}

func (m *Manager) env() []string {
	if m.Env != nil {
		return m.Env
	}
	return os.Environ()
}

func (m *Manager) envGet(key string) string {
	return envValue(m.env(), key)
}

func envValue(env []string, key string) string {
	prefix := key + "="
	for i := len(env) - 1; i >= 0; i-- {
		if strings.HasPrefix(env[i], prefix) {
			return strings.TrimPrefix(env[i], prefix)
		}
	}
	return ""
}

func (m *Manager) run(ctx context.Context, args []string) (string, error) {
	if m.Run != nil {
		return m.Run(ctx, args, m.env())
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = m.env()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	if err != nil {
		return string(b), fmt.Errorf("%s failed: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return string(b), nil
}

func (m *Manager) runBytes(ctx context.Context, args []string) ([]byte, error) {
	if m.RunBytes != nil {
		return m.RunBytes(ctx, args, m.env())
	}
	if m.Run != nil {
		out, err := m.Run(ctx, args, m.env())
		return []byte(out), err
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = m.env()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	if err != nil {
		return b, fmt.Errorf("%s failed: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return b, nil
}

func ensurePrivateSocketDir(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("unsafe socket directory %s", dir)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Getuid() {
		return fmt.Errorf("socket directory %s not owned by uid %d", dir, os.Getuid())
	}
	if info.Mode().Perm() != 0700 {
		if err := os.Chmod(dir, 0700); err != nil {
			return err
		}
	}
	return nil
}

func ControlPath(ep config.Endpoint, stateDir string, env []string) string {
	h := sha256.Sum256([]byte(strconv.Itoa(os.Getuid()) + "\x00" + ep.SSH))
	name := "s-" + hex.EncodeToString(h[:6]) + ".sock"
	candidates := make([]string, 0, 3)
	if stateDir != "" {
		candidates = append(candidates, filepath.Join(stateDir, "ssh"))
	}
	if runtimeDir := envValue(env, "XDG_RUNTIME_DIR"); filepath.IsAbs(runtimeDir) {
		candidates = append(candidates, filepath.Join(runtimeDir, "bb-ssh"))
	}
	if stateDir == "" {
		candidates = append(candidates, filepath.Join(defaultStateDir(ep, env), "ssh"))
	}
	for _, dir := range candidates {
		sock := filepath.Join(dir, name)
		if len(sock) <= 100 && ensurePrivateSocketDir(dir) == nil {
			return sock
		}
	}
	shortDir := func(base string) string {
		return filepath.Join(base, fmt.Sprintf("bb-%d-%s", os.Getuid(), hex.EncodeToString(h[8:12])))
	}
	for _, base := range []string{os.TempDir(), "/tmp"} {
		private := shortDir(base)
		sock := filepath.Join(private, name)
		if len(sock) <= 100 && ensurePrivateSocketDir(private) == nil {
			return sock
		}
	}
	dir, err := os.MkdirTemp("/tmp", "bb-s-")
	if err == nil {
		sock := filepath.Join(dir, name)
		if len(sock) <= 100 && ensurePrivateSocketDir(dir) == nil {
			return sock
		}
		_ = os.Remove(dir)
	}
	return ""
}

func ControlArgs(ep config.Endpoint, stateDir string, env []string) []string {
	return []string{"-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "-o", "ControlMaster=auto", "-o", "ControlPersist=300", "-o", "ControlPath=" + ControlPath(ep, stateDir, env)}
}

func (m *Manager) controlPath() string {
	return ControlPath(m.Endpoint, m.StateDir, m.env())
}

func (m *Manager) ssh(script string) []string {
	args := append([]string{"ssh", "-T"}, ControlArgs(m.Endpoint, m.StateDir, m.env())...)
	return append(args, m.Endpoint.SSH, script)
}

// Close exits the SSH control master created by the manager's batched calls.
func (m *Manager) Close(ctx context.Context) error {
	if err := m.validate(); err != nil {
		return err
	}
	args := []string{"ssh", "-T", "-S", m.controlPath(), "-O", "exit", m.Endpoint.SSH}
	_, err := m.run(ctx, args)
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "no such file") {
		return nil
	}
	return err
}

func (m *Manager) stateDir() string {
	if m.StateDir != "" {
		return m.StateDir
	}
	return defaultStateDir(m.Endpoint, m.env())
}

func defaultStateDir(ep config.Endpoint, env []string) string {
	if dir := envValue(env, "BLACKBURN_SIM_STATE_DIR"); dir != "" {
		return dir
	}
	base := envValue(env, "XDG_STATE_HOME")
	if base == "" {
		home := envValue(env, "HOME")
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		if home == "" {
			base = os.TempDir()
		} else {
			base = filepath.Join(home, ".local/state")
		}
	}
	name := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			return r
		}
		return '-'
	}, ep.SSH)
	name = strings.Trim(name, "-.")
	if name == "" {
		name = "endpoint"
	}
	if len(name) > 48 {
		name = name[:48]
	}
	h := sha256.Sum256([]byte(ep.SSH))
	return filepath.Join(base, "blackburn", "sim", name+"-"+hex.EncodeToString(h[:4]))
}

func (m *Manager) project() (string, error) {
	dir := m.ProjectDir
	if dir == "" {
		var err error
		dir, err = os.Getwd()
		if err != nil {
			return "", err
		}
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if root, err := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel").Output(); err == nil {
		dir = strings.TrimSpace(string(root))
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	return filepath.Clean(dir), nil
}

func projectKey(project string) string {
	h := sha256.Sum256([]byte(project))
	return hex.EncodeToString(h[:])
}

type lockedState struct {
	dir string
	f   *os.File
}

func (m *Manager) lock() (*lockedState, error) {
	dir := m.stateDir()
	for _, sub := range []string{"claims", "holders"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0700); err != nil {
			return nil, err
		}
	}
	f, err := os.OpenFile(filepath.Join(dir, "pool.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return &lockedState{dir: dir, f: f}, nil
}

func (s *lockedState) unlock() {
	_ = syscall.Flock(int(s.f.Fd()), syscall.LOCK_UN)
	_ = s.f.Close()
}

func (s *lockedState) claimPath(project string) string {
	return filepath.Join(s.dir, "claims", projectKey(project))
}

func (s *lockedState) readClaim(path string) (Claim, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Claim{}, false
	}
	var c Claim
	if json.Unmarshal(b, &c) != nil || validateUDID(c.UDID) != nil || c.Project == "" {
		return Claim{}, false
	}
	return c, true
}

func (s *lockedState) writeClaim(c Claim) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	path := s.claimPath(c.Project)
	tmp, err := os.CreateTemp(filepath.Dir(path), ".claim-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err = tmp.Chmod(0600); err == nil {
		_, err = tmp.Write(append(b, '\n'))
	}
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), path)
}

func (s *lockedState) claims(pruneBad bool) ([]Claim, error) {
	entries, err := os.ReadDir(filepath.Join(s.dir, "claims"))
	if err != nil {
		return nil, err
	}
	claims := make([]Claim, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		path := filepath.Join(s.dir, "claims", entry.Name())
		claim, ok := s.readClaim(path)
		if !ok {
			if pruneBad {
				if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
					return nil, err
				}
			}
			continue
		}
		claims = append(claims, claim)
	}
	return claims, nil
}

func (s *lockedState) holders(pruneDead bool) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(s.dir, "holders"))
	if err != nil {
		return nil, err
	}
	var udids []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		i := strings.LastIndexByte(name, '.')
		if i <= 0 || validateUDID(name[:i]) != nil {
			if pruneDead {
				_ = os.Remove(filepath.Join(s.dir, "holders", name))
			}
			continue
		}
		pid, parseErr := strconv.Atoi(name[i+1:])
		if parseErr != nil || pid < 1 || !pidAlive(pid) {
			if pruneDead {
				_ = os.Remove(filepath.Join(s.dir, "holders", name))
			}
			continue
		}
		udids = append(udids, strings.ToUpper(name[:i]))
	}
	return udids, nil
}

func pidAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func (m *Manager) RegisterHolder(udid string) func() {
	if m.validate() != nil || validateUDID(udid) != nil {
		return func() {}
	}
	s, err := m.lock()
	if err != nil {
		return func() {}
	}
	path := filepath.Join(s.dir, "holders", strings.ToUpper(udid)+"."+strconv.Itoa(os.Getpid()))
	err = os.WriteFile(path, []byte(strconv.Itoa(os.Getpid())+"\n"), 0600)
	s.unlock()
	if err != nil {
		return func() {}
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			state, lockErr := m.lock()
			if lockErr == nil {
				_ = os.Remove(path)
				state.unlock()
			}
		})
	}
}

func (m *Manager) HasClaims() bool {
	if m.validate() != nil {
		return false
	}
	s, err := m.lock()
	if err != nil {
		return false
	}
	defer s.unlock()
	claims, err := s.claims(false)
	if err != nil || len(claims) > 0 {
		return err == nil && len(claims) > 0
	}
	holders, err := s.holders(false)
	return err == nil && len(holders) > 0
}

func (m *Manager) ClearClaims() error {
	if err := m.validate(); err != nil {
		return err
	}
	s, err := m.lock()
	if err != nil {
		return err
	}
	defer s.unlock()
	entries, err := os.ReadDir(filepath.Join(s.dir, "claims"))
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := os.Remove(filepath.Join(s.dir, "claims", entry.Name())); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

type deviceList struct {
	Devices map[string][]Device `json:"devices"`
}

func (m *Manager) listDevices(ctx context.Context) ([]Device, error) {
	out, err := m.run(ctx, m.ssh(shell("xcrun", "simctl", "list", "devices", "available", "-j")))
	if err != nil {
		return nil, err
	}
	var listed deviceList
	if err := json.Unmarshal([]byte(out), &listed); err != nil {
		return nil, fmt.Errorf("decode simulator list: %w", err)
	}
	var devices []Device
	for runtime, runtimeDevices := range listed.Devices {
		for _, device := range runtimeDevices {
			device.Runtime = runtime
			if device.IsAvailable && validateUDID(device.UDID) == nil {
				devices = append(devices, device)
			}
		}
	}
	return devices, nil
}

func liveDevice(devices []Device, udid string) (Device, bool) {
	for _, device := range devices {
		if strings.EqualFold(device.UDID, udid) && device.IsAvailable {
			return device, true
		}
	}
	return Device{}, false
}

var poolSuffix = regexp.MustCompile(`(?i)\((?:blackburn|macbox)\s+([^)]*)\)\s*$`)

func poolRank(name, simProfile string) int {
	match := poolSuffix.FindStringSubmatch(name)
	if len(match) != 2 {
		return -1
	}
	suffix := strings.ReplaceAll(strings.ToLower(strings.Join(strings.Fields(match[1]), " ")), "-", " ")
	ranking := []string{"slim 1", "slim 2", "slim", "small", "sharp", "full"}
	if simProfile == "dedicated" || simProfile == "full" {
		ranking = []string{"full", "sharp", "slim 1", "slim 2", "slim", "small"}
	}
	for rank, candidate := range ranking {
		if suffix == candidate {
			return rank
		}
	}
	return -1
}

func chooseDevice(devices []Device, claimed map[string]bool, simProfile string) (Device, error) {
	var pool, iphones []Device
	for _, device := range devices {
		if claimed[strings.ToUpper(device.UDID)] {
			continue
		}
		if poolRank(device.Name, simProfile) >= 0 {
			pool = append(pool, device)
		} else if strings.Contains(strings.ToLower(device.Name), "iphone") {
			iphones = append(iphones, device)
		}
	}
	sort.Slice(pool, func(i, j int) bool {
		bi, bj := strings.EqualFold(pool[i].State, "Booted"), strings.EqualFold(pool[j].State, "Booted")
		if bi != bj {
			return bi
		}
		return poolRank(pool[i].Name, simProfile) < poolRank(pool[j].Name, simProfile)
	})
	if len(pool) > 0 {
		return pool[0], nil
	}
	sort.Slice(iphones, func(i, j int) bool {
		if strings.EqualFold(iphones[i].State, "Booted") != strings.EqualFold(iphones[j].State, "Booted") {
			return strings.EqualFold(iphones[i].State, "Booted")
		}
		return iphones[i].Name < iphones[j].Name
	})
	if len(iphones) > 0 {
		return iphones[0], nil
	}
	return Device{}, fmt.Errorf("no available iPhone simulators found; create an iOS runtime and simulator with `xcrun simctl create`, then retry")
}

func (m *Manager) Up(ctx context.Context) (string, error) {
	if err := m.validate(); err != nil {
		return "", err
	}
	project, err := m.project()
	if err != nil {
		return "", err
	}
	devices, err := m.listDevices(ctx)
	if err != nil {
		return "", err
	}
	available := make(map[string]bool, len(devices))
	for _, device := range devices {
		available[strings.ToUpper(device.UDID)] = true
	}
	s, err := m.lock()
	if err != nil {
		return "", err
	}
	claims, err := s.claims(true)
	if err != nil {
		s.unlock()
		return "", err
	}
	occupied := make(map[string]string)
	for _, claim := range claims {
		if available[strings.ToUpper(claim.UDID)] {
			occupied[strings.ToUpper(claim.UDID)] = claim.Project
		} else if claim.Project != project {
			_ = os.Remove(s.claimPath(claim.Project))
		}
	}
	currentPath := s.claimPath(project)
	var selected Device
	if current, ok := s.readClaim(currentPath); ok && available[strings.ToUpper(current.UDID)] {
		if occupied[strings.ToUpper(current.UDID)] == project {
			selected, _ = liveDevice(devices, current.UDID)
		}
	}
	if selected.UDID == "" {
		_ = os.Remove(currentPath)
		if m.DeviceHint != "" {
			device, ok := liveDevice(devices, m.DeviceHint)
			if !ok {
				s.unlock()
				return "", fmt.Errorf("device hint %q is not an available simulator", m.DeviceHint)
			}
			if owner := occupied[strings.ToUpper(device.UDID)]; owner != "" && owner != project {
				s.unlock()
				return "", fmt.Errorf("device hint %q is already claimed by %s", device.UDID, owner)
			}
			selected = device
		} else {
			claimed := make(map[string]bool, len(occupied))
			for udid := range occupied {
				claimed[udid] = true
			}
			selected, err = chooseDevice(devices, claimed, m.SimProfile)
			if err != nil {
				s.unlock()
				return "", err
			}
		}
	}
	claim := Claim{UDID: selected.UDID, Project: project, UpdatedAt: time.Now().UTC()}
	if err := s.writeClaim(claim); err != nil {
		s.unlock()
		return "", err
	}
	s.unlock()
	if err := m.ensureBooted(ctx, selected.UDID, selected); err != nil {
		var rollbackErr error
		if state, lockErr := m.lock(); lockErr == nil {
			if current, ok := state.readClaim(state.claimPath(project)); ok && current.Project == claim.Project && strings.EqualFold(current.UDID, claim.UDID) && current.UpdatedAt.Equal(claim.UpdatedAt) {
				if removeErr := os.Remove(state.claimPath(project)); removeErr != nil && !os.IsNotExist(removeErr) {
					rollbackErr = fmt.Errorf("remove failed simulator claim: %w", removeErr)
				}
			}
			state.unlock()
		} else {
			rollbackErr = fmt.Errorf("lock simulator pool to remove failed claim: %w", lockErr)
		}
		return "", errors.Join(err, rollbackErr)
	}
	return selected.UDID, nil
}

func (m *Manager) ensureBooted(ctx context.Context, udid string, device Device) error {
	if !strings.EqualFold(device.State, "Booted") {
		script := shell("xcrun", "simctl", "boot", udid) + " && " + shell("xcrun", "simctl", "bootstatus", udid, "-b")
		if _, err := m.run(ctx, m.ssh(script)); err != nil {
			return err
		}
	}
	if !m.KeepFrontend {
		const quit = `osascript -e 'tell application "Simulator" to quit' >/dev/null 2>&1 || pkill -x Simulator >/dev/null 2>&1 || true`
		if _, err := m.run(ctx, m.ssh(quit)); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) UDID(ctx context.Context) (string, error) {
	if err := m.validate(); err != nil {
		return "", err
	}
	if m.DeviceHint != "" {
		return m.DeviceHint, nil
	}
	project, err := m.project()
	if err != nil {
		return "", err
	}
	s, err := m.lock()
	if err != nil {
		return "", err
	}
	defer s.unlock()
	claim, ok := s.readClaim(s.claimPath(project))
	if !ok {
		return "", fmt.Errorf("no simulator is leased to checkout %s; run sim up first", project)
	}
	return claim.UDID, nil
}

func (m *Manager) Status(ctx context.Context) (PoolStatus, error) {
	if err := m.validate(); err != nil {
		return PoolStatus{}, err
	}
	project, err := m.project()
	if err != nil {
		return PoolStatus{}, err
	}
	s, err := m.lock()
	if err != nil {
		return PoolStatus{}, err
	}
	claims, err := s.claims(true)
	if err != nil {
		s.unlock()
		return PoolStatus{}, err
	}
	status := PoolStatus{Endpoint: m.Endpoint, StateDir: s.dir, ProjectDir: project, Claims: claims}
	currentPath := s.claimPath(project)
	if claim, ok := s.readClaim(currentPath); ok {
		status.LeasedUDID = claim.UDID
	}
	s.unlock()
	devices, err := m.listDevices(ctx)
	if err != nil {
		return PoolStatus{}, err
	}
	for _, device := range devices {
		if strings.EqualFold(device.State, "Booted") {
			status.BootedDevices = append(status.BootedDevices, device)
		}
	}
	sort.Slice(status.Claims, func(i, j int) bool { return status.Claims[i].Project < status.Claims[j].Project })
	sort.Slice(status.BootedDevices, func(i, j int) bool { return status.BootedDevices[i].Name < status.BootedDevices[j].Name })
	return status, nil
}

func (m *Manager) Install(ctx context.Context, appPath string) error {
	if err := m.validate(); err != nil {
		return err
	}
	info, err := os.Stat(appPath)
	if err != nil {
		return fmt.Errorf("app path: %w", err)
	}
	if !info.IsDir() || filepath.Ext(appPath) != ".app" {
		return fmt.Errorf("app path must be an .app directory")
	}
	udid, err := m.UDID(ctx)
	if err != nil {
		return err
	}
	if err := validateUDID(udid); err != nil {
		return err
	}
	abs, err := filepath.Abs(appPath)
	if err != nil {
		return err
	}
	remoteDir := ".blackburn/sim-apps/" + strings.ToUpper(udid) + "/"
	sshCommand := strings.Join(append([]string{"ssh", "-T"}, ControlArgs(m.Endpoint, m.StateDir, m.env())...), " ")
	args := []string{"rsync", "-az", "--delete", "-e", sshCommand, "--", abs, m.Endpoint.SSH + ":" + remoteDir}
	if _, err := m.run(ctx, args); err != nil {
		return err
	}
	remoteApp := `"$HOME/.blackburn/sim-apps/` + strings.ToUpper(udid) + `/"` + quote(filepath.Base(appPath))
	script := "mkdir -p \"$HOME/.blackburn/sim-apps/" + strings.ToUpper(udid) + "\" && " + shell("xcrun", "simctl", "install", udid) + " " + remoteApp
	_, err = m.run(ctx, m.ssh(script))
	return err
}

func (m *Manager) Shot(ctx context.Context, outputPath string) error {
	if err := m.validate(); err != nil {
		return err
	}
	udid, err := m.UDID(ctx)
	if err != nil {
		return err
	}
	if err := validateUDID(udid); err != nil {
		return err
	}
	script := `set -e; tmp=$(mktemp "${TMPDIR:-/tmp}/bb-shot.XXXXXX"); trap 'rm -f -- "$tmp"' EXIT; ` + shell("xcrun", "simctl", "io", udid, "screenshot", "--type=png") + ` "$tmp" >/dev/null 2>&1; cat -- "$tmp"`
	png, err := m.runBytes(ctx, m.ssh(script))
	if err != nil {
		return err
	}
	if !bytes.HasPrefix(png, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return fmt.Errorf("simulator screenshot returned invalid PNG output (%d bytes)", len(png))
	}
	dir := filepath.Dir(outputPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".blackburn-shot-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err = tmp.Chmod(0644); err == nil {
		_, err = tmp.Write(png)
	}
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), outputPath)
}

func (m *Manager) Down(ctx context.Context) error {
	if err := m.validate(); err != nil {
		return err
	}
	project, err := m.project()
	if err != nil {
		return err
	}
	s, err := m.lock()
	if err != nil {
		return err
	}
	defer s.unlock()
	path := s.claimPath(project)
	claim, ok := s.readClaim(path)
	if ok {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	} else if m.DeviceHint != "" {
		if err := validateUDID(m.DeviceHint); err != nil {
			return err
		}
		claim.UDID, ok = m.DeviceHint, true
	}
	if !ok {
		return nil
	}
	claims, err := s.claims(true)
	if err != nil {
		return err
	}
	for _, other := range claims {
		if strings.EqualFold(other.UDID, claim.UDID) {
			return nil
		}
	}
	holders, err := s.holders(true)
	if err != nil {
		return err
	}
	for _, holder := range holders {
		if strings.EqualFold(holder, claim.UDID) {
			return nil
		}
	}
	if !m.KeepFrontend || m.Endpoint.IsLocalVM() {
		_, err = m.run(ctx, m.ssh(shell("xcrun", "simctl", "shutdown", claim.UDID)))
	}
	return err
}

func parseHolderUDID(name string) (string, bool) {
	i := strings.LastIndexByte(name, '.')
	if i <= 0 {
		return "", false
	}
	udid := strings.ToUpper(name[:i])
	return udid, validateUDID(udid) == nil
}

func (m *Manager) ReleaseAll(ctx context.Context) error {
	if err := m.validate(); err != nil {
		return err
	}
	s, err := m.lock()
	if err != nil {
		return err
	}
	defer s.unlock()
	claims, err := s.claims(true)
	if err != nil {
		return err
	}
	udids := map[string]bool{}
	for _, claim := range claims {
		udids[strings.ToUpper(claim.UDID)] = true
	}
	entries, err := os.ReadDir(filepath.Join(s.dir, "holders"))
	if err != nil {
		return err
	}
	for _, entry := range entries {
		udid, ok := parseHolderUDID(entry.Name())
		if ok {
			udids[udid] = true
		}
		if err := os.Remove(filepath.Join(s.dir, "holders", entry.Name())); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	for _, claim := range claims {
		if err := os.Remove(s.claimPath(claim.Project)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if m.KeepFrontend && !m.Endpoint.IsLocalVM() {
		return nil
	}
	var failures []error
	for udid := range udids {
		if _, err := m.run(ctx, m.ssh(shell("xcrun", "simctl", "shutdown", udid))); err != nil {
			failures = append(failures, fmt.Errorf("shutdown %s: %w", udid, err))
		}
	}
	return errors.Join(failures...)
}

func (m *Manager) AgentDevice(ctx context.Context, args ...string) (string, error) {
	if err := m.validate(); err != nil {
		return "", err
	}
	if len(args) == 0 {
		return "", fmt.Errorf("agent-device subcommand is required")
	}
	for _, arg := range args {
		if arg == "" {
			return "", fmt.Errorf("agent-device arguments must be non-empty")
		}
	}
	udid, err := m.UDID(ctx)
	if err != nil {
		return "", err
	}
	if err := validateUDID(udid); err != nil {
		return "", err
	}
	base := []string{"--session", "blackburn-" + strings.ToUpper(udid), "--udid", strings.ToUpper(udid)}
	joined := shell(append(base, args...)...)
	pinned := `"$HOME/.blackburn/agent-device/bin/agent-device"`
	script := `if [ -x "$HOME/.blackburn/agent-device/bin/agent-device" ]; then exec ` + pinned + ` ` + joined + `; fi; if command -v npx >/dev/null 2>&1 && npx --no-install agent-device --version >/dev/null 2>&1; then exec npx --no-install agent-device ` + joined + `; fi; exec agent-device ` + joined
	return m.run(ctx, m.ssh(script))
}

func (m *Manager) BootID(ctx context.Context) (string, error) {
	if err := m.validate(); err != nil {
		return "", err
	}
	out, err := m.run(ctx, m.ssh(shell("sysctl", "-n", "kern.boottime")))
	return strings.TrimSpace(out), err
}
