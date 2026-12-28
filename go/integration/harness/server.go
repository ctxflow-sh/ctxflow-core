package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// Server is a `ctxflow serve` child process against the test database.
type Server struct {
	// BaseURL is http://127.0.0.1:<port>.
	BaseURL string
	// Port is the port the server was told to listen on.
	Port int

	cfg    *serverConfig
	cmd    *exec.Cmd
	out    *tailBuffer
	exited chan struct{}
	code   int
}

// Output is the last 64 KB the server wrote to stdout and stderr (its JSON log lines).
func (s *Server) Output() string { return s.out.String() }

// hasExited reports whether the process is gone.
func (s *Server) hasExited() bool {
	select {
	case <-s.exited:
		return true
	default:
		return false
	}
}

// stop sends SIGTERM and waits up to 10 s, then kills the process.
func (s *Server) stop() {
	if s.hasExited() {
		return
	}
	_ = s.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-s.exited:
	case <-time.After(10 * time.Second):
		_ = s.cmd.Process.Kill()
		<-s.exited
	}
}

// Stop ends the process as a deploy does (SIGTERM) and waits for it to be gone: what it was doing in the background has
// ended too.
func (s *Server) Stop() { s.stop() }

// Kill ends the process at once with SIGKILL, as a crash or a deploy that does not wait would, and waits for it to be
// gone. The database keeps whatever the process had not committed.
func (s *Server) Kill() {
	if s.hasExited() {
		return
	}
	_ = s.cmd.Process.Kill()
	<-s.exited
}

// tailBuffer keeps the last 64 KB written to it.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if len(b.buf) > 65536 {
		b.buf = b.buf[len(b.buf)-65536:]
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

// serverConfig is what the options of StartServer change.
type serverConfig struct {
	env   map[string]string
	unset map[string]bool
	dbURL string
}

// ServerOption changes the configuration of a server started by StartServer or StartRefused.
type ServerOption func(*serverConfig)

// WithEnv sets a variable of the server on top of the working test configuration.
func WithEnv(name, value string) ServerOption {
	return func(c *serverConfig) { c.env[name] = value }
}

// WithEnvMap sets every variable of vars (see WithEnv).
func WithEnvMap(vars map[string]string) ServerOption {
	return func(c *serverConfig) {
		maps.Copy(c.env, vars)
	}
}

// WithoutEnv removes variables of the working test configuration.
func WithoutEnv(names ...string) ServerOption {
	return func(c *serverConfig) {
		for _, n := range names {
			c.unset[n] = true
		}
	}
}

// WithDatabaseURL runs the server as another database role (default: the app role, AppURL).
func WithDatabaseURL(url string) ServerOption {
	return func(c *serverConfig) { c.dbURL = url }
}

// authSecret signs the session cookies of the test servers; SeedMember signs with the same.
const authSecret = "integration-test-secret-0123456789abcdef"

// reservedPorts are the ports handed out by this process: no two servers ever share one.
var (
	reservedMu    sync.Mutex
	reservedPorts = map[int]bool{}
)

func freePort() (int, error) {
	for {
		l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
		if err != nil {
			return 0, err
		}
		addr, ok := l.Addr().(*net.TCPAddr)
		_ = l.Close()
		if !ok {
			return 0, errors.New("listener without a TCP address")
		}
		port := addr.Port
		reservedMu.Lock()
		taken := reservedPorts[port]
		reservedPorts[port] = true
		reservedMu.Unlock()
		if !taken {
			return port, nil
		}
	}
}

// ClosedPort is a port nobody listens on and no server of this process will use: a service on it is down.
func ClosedPort(t testing.TB) int {
	t.Helper()
	port, err := freePort()
	if err != nil {
		t.Fatalf("free port: %v", err)
	}
	return port
}

// inheritedEnv are the variables of the test runner the server may see: it runs as in production, whatever else
// the runner has set.
var inheritedEnv = regexp.MustCompile(`^(PATH|HOME|LANG|TZ)$`)

// serverEnv is the environment of the server: the working test configuration changed by the options.
func serverEnv(c *serverConfig, port int) []string {
	env := map[string]string{
		"PORT":                   strconv.Itoa(port),
		"HOST":                   "127.0.0.1",
		"CTXFLOW_DATABASE_URL":   c.dbURL,
		"CTXFLOW_AUTH_SECRET":    authSecret,
		"CTXFLOW_BASE_URL":       fmt.Sprintf("http://127.0.0.1:%d", port),
		"CTXFLOW_MAIL_TRANSPORT": "log",
		"CTXFLOW_AUTH_METHODS":   "magic-link",
		"CTXFLOW_SPA_DIR":        spaDir,
		// The test database is migrated by the harness: the server must not (the binary migrates at start by default).
		"CTXFLOW_UPGRADE_MODE": "manual",
		// No test server asks the public hub for the list prices; the tests of the list set their own hub and period.
		"CTXFLOW_PRICE_LIST_REFRESH_DAYS": "0",
	}
	maps.Copy(env, c.env)
	for k := range c.unset {
		delete(env, k)
	}
	var out []string
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); inheritedEnv.MatchString(name) {
			out = append(out, kv)
		}
	}
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	return out
}

func newConfig(opts []ServerOption) *serverConfig {
	c := &serverConfig{env: map[string]string{}, unset: map[string]bool{}, dbURL: appURL}
	for _, o := range opts {
		o(c)
	}
	return c
}

// spawn starts the binary on a free port; it does not wait for it.
func spawn(c *serverConfig) (*Server, error) {
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(context.Background(), testBinary, "serve")
	cmd.Env = serverEnv(c, port)
	out := &tailBuffer{}
	cmd.Stdout, cmd.Stderr = out, out
	killWithParent(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	s := &Server{BaseURL: fmt.Sprintf("http://127.0.0.1:%d", port), Port: port, cfg: c, cmd: cmd, out: out, exited: make(chan struct{})}
	go func() {
		err := cmd.Wait()
		s.code = cmd.ProcessState.ExitCode()
		_ = err
		close(s.exited)
	}()
	spawned.Store(net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), s)
	return s, nil
}

// spawned are the servers this process started, by host:port, so that a failed request can tell that its server is gone.
var spawned sync.Map

// serverGone adds the end of the output of the server at host to err when that server's process has ended; a process
// that is just ending is given a moment to be reaped.
func serverGone(host string, err error) error {
	v, _ := spawned.Load(host)
	s, ok := v.(*Server)
	if !ok {
		return err
	}
	select {
	case <-s.exited:
		return fmt.Errorf("%w\nthe server process has ended (exit code %d): %s", err, s.code, tail(s.Output(), 2000))
	case <-time.After(500 * time.Millisecond):
		return err
	}
}

// portClash is true when the process died because its port was taken between freePort and listen.
func portClash(s *Server) bool {
	return strings.Contains(s.Output(), "address already in use")
}

// healthClient polls the health route; a hung server must not hang the poll.
var healthClient = &http.Client{Timeout: 2 * time.Second}

// healthy reports whether /api/v1/health answers {"status":"ok"}.
func healthy(baseURL string) bool {
	resp, err := healthClient.Get(baseURL + "/api/v1/health")
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	var body struct {
		Status string `json:"status"`
	}
	return resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&body) == nil && body.Status == "ok"
}

// StartServer starts `ctxflow serve` as the app role with the working test configuration (see the options),
// waits until /api/v1/health is ok and stops the process when the test ends. A port taken in between is retried.
func StartServer(t testing.TB, opts ...ServerOption) *Server {
	t.Helper()
	c := newConfig(opts)
	// Each server has its own temporary directory, where it keeps its copy of the price list, unless the test gives one.
	if c.env["TMPDIR"] == "" {
		c.env["TMPDIR"] = t.TempDir()
	}
	for attempt := 1; ; attempt++ {
		s, err := spawn(c)
		if err != nil {
			t.Fatalf("start server: %v", err)
		}
		if waitHealthy(s) {
			t.Cleanup(s.stop)
			return s
		}
		s.stop()
		if !portClash(s) || attempt >= 3 {
			t.Fatalf("the server did not become healthy (exited: %v): %s", s.hasExited(), tail(s.Output(), 2000))
		}
	}
}

// waitHealthy polls the health route until it is ok and the process of s is the one listening, the process exits or
// 120 s pass. A healthy answer alone may come from a server of another package that took the port first.
func waitHealthy(s *Server) bool {
	deadline := time.Now().Add(120 * time.Second)
	for time.Now().Before(deadline) && !s.hasExited() {
		if healthy(s.BaseURL) && listening(s.Port, s.cmd.Process.Pid) {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

func tail(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

// Refusal is the outcome of a server that was started with a configuration it must refuse.
type Refusal struct {
	// Code is the exit code of the process.
	Code int
	// Output is what the process wrote.
	Output string
	// EverListened is true when the port accepted a connection before the process was gone.
	EverListened bool
}

// StartRefused starts the server with a configuration it must refuse and returns how it exited. It fails the test
// when the process is still running after 30 s.
func StartRefused(t testing.TB, opts ...ServerOption) Refusal {
	t.Helper()
	c := newConfig(opts)
	for attempt := 1; ; attempt++ {
		s, err := spawn(c)
		if err != nil {
			t.Fatalf("start server: %v", err)
		}
		everListened := false
		deadline := time.Now().Add(30 * time.Second)
		for !s.hasExited() && time.Now().Before(deadline) {
			if listening(s.Port, s.cmd.Process.Pid) {
				everListened = true
			}
			time.Sleep(100 * time.Millisecond)
		}
		if !s.hasExited() {
			s.stop()
			t.Fatal("the server did not exit in 30 s")
		}
		if portClash(s) && attempt < 3 {
			continue
		}
		return Refusal{Code: s.code, Output: s.Output(), EverListened: everListened}
	}
}

// accepts is true when something accepts a TCP connection on port.
func accepts(port int) bool {
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(context.Background(), "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// listenInodes returns the inodes of the sockets in LISTEN state on port (Linux /proc/net/tcp*), or nil without procfs.
func listenInodes(port int) map[string]bool {
	root, err := os.OpenRoot("/proc/net")
	if err != nil {
		return nil
	}
	defer func() { _ = root.Close() }()
	inodes := map[string]bool{}
	hexPort := fmt.Sprintf(":%04X", port)
	for _, table := range []string{"tcp", "tcp6"} {
		data, err := root.ReadFile(table)
		if err != nil {
			return nil
		}
		for _, line := range strings.Split(string(data), "\n")[1:] {
			// f[1] local address, f[3] state (0A = LISTEN), f[9] inode
			f := strings.Fields(line)
			if len(f) > 9 && f[3] == "0A" && strings.HasSuffix(f[1], hexPort) {
				inodes[f[9]] = true
			}
		}
	}
	return inodes
}

var socketLink = regexp.MustCompile(`^socket:\[(\d+)\]$`)

// holdsSocket is true when process pid holds one of the socket inodes; ok is false when its fds cannot be read.
func holdsSocket(pid int, inodes map[string]bool) (holds, ok bool) {
	dir := fmt.Sprintf("/proc/%d/fd", pid)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		// The process is gone (reaped between the exit check and this read): it holds no socket.
		return false, true
	}
	if err != nil {
		return false, false
	}
	for _, e := range entries {
		link, err := os.Readlink(dir + "/" + e.Name())
		if err != nil {
			continue
		}
		if m := socketLink.FindStringSubmatch(link); m != nil && inodes[m[1]] {
			return true, true
		}
	}
	return false, true
}

// listening is true when the process pid itself listens on port (a server of another case on that port does not count).
func listening(port, pid int) bool {
	if !accepts(port) {
		return false
	}
	inodes := listenInodes(port)
	if inodes == nil {
		return true
	}
	holds, ok := holdsSocket(pid, inodes)
	return holds || !ok
}

// drain reads and closes a response body.
func drain(r io.ReadCloser) { _, _ = io.Copy(io.Discard, r); _ = r.Close() }

// cli runs `ctxflow <args>` as an operator does, with the configuration of a default test server on the port of s, and
// returns its standard output. It fails the test when the command fails.
func (s *Server) cli(t testing.TB, args ...string) string {
	t.Helper()
	res := runCLI(t, newConfig(nil), s.Port, args...)
	if res.ExitCode != 0 {
		t.Fatalf("ctxflow %s: exit %d\n%s%s", strings.Join(args, " "), res.ExitCode, res.Stdout, res.Stderr)
	}
	return res.Stdout
}

// OAuthClient runs `ctxflow oauth-client <args>` as an operator does and returns its standard output.
func (s *Server) OAuthClient(t testing.TB, args ...string) string {
	t.Helper()
	return s.cli(t, append([]string{"oauth-client"}, args...)...)
}

// SpanRebuild runs `ctxflow span rebuild --environment <environmentID> <args>` as an operator does (as the app role, so
// that row-level security applies): it projects again the span rows of the environment from the ledger.
func (s *Server) SpanRebuild(t testing.TB, environmentID string, args ...string) {
	t.Helper()
	s.cli(t, append([]string{"span", "rebuild", "--environment", environmentID}, args...)...)
}

// CLIResult is the outcome of a command of the binary: its exit code and what it wrote.
type CLIResult struct {
	ExitCode       int
	Stdout, Stderr string
}

// CLIAsServer runs `ctxflow <args>` with the exact configuration of s (database, base URL, auth methods) as an operator
// does, and returns the outcome whatever the exit code. It fails the test only when the process cannot run.
func (s *Server) CLIAsServer(t testing.TB, args ...string) CLIResult {
	t.Helper()
	return runCLI(t, s.cfg, s.Port, args...)
}

// RunClient runs `ctxflow <args>` as a user of the API does: the environment holds only env, so no variable of the
// server or of the test runner reaches the process. It returns the outcome whatever the exit code and fails the test
// only when the process cannot run.
func RunClient(t testing.TB, env map[string]string, args ...string) CLIResult {
	t.Helper()
	return RunClientWithInput(t, env, "", args...)
}

// noSessionBus is a D-Bus address that nothing listens on. On Linux it keeps a client process away from the keyring of
// the person who runs the tests, which is found through the bus even with no variable set. It has no effect on the
// keyring of macOS or Windows.
const noSessionBus = "unix:path=/nonexistent"

// RunClientWithInput is RunClient with stdin as the standard input of the process. env may name another session bus.
func RunClientWithInput(t testing.TB, env map[string]string, stdin string, args ...string) CLIResult {
	t.Helper()
	return runBinary(t, clientEnv(t, env, args), stdin, args...)
}

// clientEnv is the environment of a client process that runs args with env, and the guard of the keyring.
func clientEnv(t testing.TB, env map[string]string, args []string) []string {
	t.Helper()
	// Only the D-Bus keyring can be kept out of reach, so elsewhere a login that may write to the keyring is not run.
	if runtime.GOOS != "linux" && slices.Contains(args, "login") && !slices.Contains(args, "--insecure-storage") {
		t.Fatalf("this test stores a credential and can only run on Linux: on %s it could write to your real keyring", runtime.GOOS)
	}
	all := map[string]string{"DBUS_SESSION_BUS_ADDRESS": noSessionBus}
	maps.Copy(all, env)
	// Never nil: a nil environment would make the process inherit the one of the test runner.
	vars := make([]string, 0, len(all))
	for name, value := range all {
		vars = append(vars, name+"="+value)
	}
	return vars
}

// runCLI runs a command of the binary with the environment of a server with cfg on port.
func runCLI(t testing.TB, cfg *serverConfig, port int, args ...string) CLIResult {
	t.Helper()
	return runBinary(t, serverEnv(cfg, port), "", args...)
}

// runBinary is the one way to launch the binary for a command: it runs it with exactly the environment env and with
// stdin as its standard input.
func runBinary(t testing.TB, env []string, stdin string, args ...string) CLIResult {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), testBinary)
	cmd.Args = append(cmd.Args, args...)
	cmd.Env = env
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatalf("ctxflow %s: %v", strings.Join(args, " "), err)
	}
	return CLIResult{ExitCode: cmd.ProcessState.ExitCode(), Stdout: stdout.String(), Stderr: stderr.String()}
}

// ResetPassword runs `ctxflow reset-password --email <email> <args>` as an operator does (see CLIAsServer).
func (s *Server) ResetPassword(t testing.TB, email string, args ...string) CLIResult {
	t.Helper()
	return s.CLIAsServer(t, append([]string{"reset-password", "--email", email}, args...)...)
}
