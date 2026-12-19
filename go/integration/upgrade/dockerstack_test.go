//go:build upgrade

package upgrade

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The database roles of the throwaway database; each one has its own name as its password.
const (
	adminRole = "postgres"
	ownerRole = "ctxflow"
	appRole   = "ctxflow_app"
)

// result is a finished docker command: its exit status, its merged stdout and stderr, and whether the timeout ended it.
type result struct {
	status   int
	output   string
	timedOut bool
}

// docker runs `docker args...` and returns its status and output. When timeout is not zero, the command gets SIGTERM
// after it (which the docker client passes on to its container) and SIGKILL 5 s later. A non-zero exit does not fail the
// test; a docker that cannot start does.
func docker(t testing.TB, timeout time.Duration, args ...string) result {
	t.Helper()
	ctx := context.Background()
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, "docker")
	cmd.Args = append(cmd.Args, args...)
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	timedOut := ctx.Err() != nil
	if err == nil {
		return result{output: string(out), timedOut: timedOut}
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return result{status: max(exit.ExitCode(), 1), output: string(out), timedOut: timedOut}
	}
	if timedOut {
		// Wait reports the context error, not the exit error, of a command that the timeout ended.
		return result{status: 1, output: string(out), timedOut: true}
	}
	t.Fatalf("docker %s: %v", strings.Join(args, " "), err)
	return result{}
}

// dockerOK is docker for a command that must succeed; it fails the test with the output otherwise.
func dockerOK(t testing.TB, args ...string) string {
	t.Helper()
	r := docker(t, 0, args...)
	if r.status != 0 {
		t.Fatalf("docker %s -> %d\n%s", strings.Join(args, " "), r.status, r.output)
	}
	return r.output
}

// envFlags is the `-e KEY=value` arguments of env, in key order.
func envFlags(env map[string]string) []string {
	var flags []string
	for _, k := range slices.Sorted(maps.Keys(env)) {
		flags = append(flags, "-e", k+"="+env[k])
	}
	return flags
}

// coreContainer is a container that runs the core image: started detached, its log kept when it stops.
type coreContainer struct {
	name    string
	baseURL string
}

// dockerStack is a throwaway Postgres 17 and a network for one test run, with names unique to this process. Everything
// it starts is removed by down, also after a failure.
type dockerStack struct {
	// id is the prefix of every name of this run. CI sets CTXFLOW_UPGRADE_RUN_ID, so a step can remove what a killed run left.
	id      string
	network string
	db      string
	// logs holds the log of every container this stack ran (kept after the container is removed), by name.
	logs map[string]string
	// names lists the containers in the order they were started.
	names []string
}

// newDockerStack names a stack: by CTXFLOW_UPGRADE_RUN_ID, or by the process id and the time.
func newDockerStack() *dockerStack {
	suffix := os.Getenv("CTXFLOW_UPGRADE_RUN_ID")
	if suffix == "" {
		suffix = strconv.Itoa(os.Getpid()) + "-" + strconv.FormatInt(time.Now().UnixMilli(), 36)
	}
	id := "ctxflow-upgrade-" + suffix
	return &dockerStack{id: id, network: id + "-net", db: id + "-db", logs: map[string]string{}}
}

// url is the database URL of user as the containers on the stack network see it. The throwaway database gives every role
// (postgres, ctxflow, ctxflow_app) its own name as its password; `bootstrap-roles` creates the last two.
func (s *dockerStack) url(user string) string {
	return fmt.Sprintf("postgres://%[1]s:%[1]s@%[2]s:5432/ctxflow", user, s.db)
}

// psqlArgs is the docker exec command that runs sql as the database admin.
func (s *dockerStack) psqlArgs(sql string, flags ...string) []string {
	args := append([]string{"exec", s.db, "psql", "-h", "127.0.0.1", "-U", "postgres", "-d", "ctxflow"}, flags...)
	return append(args, "-Atc", sql)
}

// up creates the network and the database, and waits until the database accepts connections.
func (s *dockerStack) up(t testing.TB) {
	t.Helper()
	dockerOK(t, "network", "create", s.network)
	dockerOK(t, "run", "-d", "--name", s.db, "--network", s.network, "-e", "POSTGRES_PASSWORD=postgres",
		"-e", "POSTGRES_DB=ctxflow", "postgres:17")
	for range 60 {
		// pg_isready is true during the first-start init too, so ask a real query over TCP.
		if docker(t, 0, s.psqlArgs("select 1")...).status == 0 {
			return
		}
		time.Sleep(time.Second)
	}
	t.Fatal("the database did not accept connections")
}

// run runs a one-shot command of image (migrate, rebuild, bootstrap-roles) on the stack network and keeps its log.
func (s *dockerStack) run(t testing.TB, image string, command []string, env map[string]string, timeout time.Duration) result {
	t.Helper()
	name := fmt.Sprintf("%s-run-%d", s.id, len(s.names))
	s.names = append(s.names, name)
	args := append([]string{"run", "--rm", "--name", name, "--network", s.network}, envFlags(env)...)
	r := docker(t, timeout, append(append(args, image), command...)...)
	if r.timedOut {
		// The container must not outlive its probe: remove it (the client may have been killed before it passed the signal on).
		docker(t, 0, "rm", "-f", "-v", name)
	}
	s.logs[name] = fmt.Sprintf("$ %s (%s)\n%s", strings.Join(command, " "), image, r.output)
	return r
}

// bootstrapRoles runs the `bootstrap-roles` command of image as the admin.
func (s *dockerStack) bootstrapRoles(t testing.TB, image string) result {
	t.Helper()
	return s.run(t, image, []string{"bootstrap-roles"}, map[string]string{
		"CTXFLOW_ADMIN_URL":      s.url(adminRole),
		"CTXFLOW_OWNER_PASSWORD": ownerRole,
		"CTXFLOW_APP_PASSWORD":   appRole,
	}, 0)
}

// psql runs sql as the database admin and returns what psql prints (unaligned, tuples only).
func (s *dockerStack) psql(t testing.TB, sql string) string {
	t.Helper()
	return dockerOK(t, s.psqlArgs(sql, "-v", "ON_ERROR_STOP=1")...)
}

// serve starts image as the server (`serve`) on a host port Docker picks, with the environment env, and waits until
// /api/v1/health is ok. It fails at once, with the log, when the container exits.
func (s *dockerStack) serve(t testing.TB, label, image string, env map[string]string, timeout time.Duration) coreContainer {
	t.Helper()
	name := s.id + "-" + label
	s.names = append(s.names, name)
	args := append([]string{"run", "-d", "--name", name, "--network", s.network, "-p", "127.0.0.1::3000"}, envFlags(env)...)
	dockerOK(t, append(args, image, "serve")...)
	// `docker port` prints 127.0.0.1:<port> (and a second line for IPv6 when published there).
	mapped, _, _ := strings.Cut(strings.TrimSpace(dockerOK(t, "port", name, "3000/tcp")), "\n")
	port := mapped[strings.LastIndex(mapped, ":")+1:]
	c := coreContainer{name: name, baseURL: "http://127.0.0.1:" + port}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if state := docker(t, 0, "inspect", "-f", "{{.State.Running}}", name); strings.TrimSpace(state.output) != "true" {
			t.Fatalf("%s exited before it was healthy:\n%s", label, s.stop(t, name))
		}
		if healthy(c.baseURL) {
			return c
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("%s was not healthy in %s:\n%s", label, timeout, s.stop(t, name))
	return c
}

// healthy reports whether GET baseURL/api/v1/health answers {"status":"ok"}.
func healthy(baseURL string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/v1/health", http.NoBody)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	var body struct {
		Status string `json:"status"`
	}
	return json.NewDecoder(resp.Body).Decode(&body) == nil && body.Status == "ok"
}

// snapshotLogs copies the log of every container that still exists into logs.
func (s *dockerStack) snapshotLogs(t testing.TB) {
	t.Helper()
	for _, name := range s.names {
		if log := docker(t, 0, "logs", name); log.status == 0 {
			s.logs[name] = log.output
		}
	}
}

// logOf is the current log of a container that still runs.
func (s *dockerStack) logOf(t testing.TB, name string) string {
	t.Helper()
	return docker(t, 0, "logs", name).output
}

// stop stops and removes a container, keeping its log, and returns the log. It is safe to call twice.
func (s *dockerStack) stop(t testing.TB, name string) string {
	t.Helper()
	// A graceful stop first, as an operator does; rm -f then removes it even when that failed.
	docker(t, 0, "stop", "-t", "20", name)
	if log := docker(t, 0, "logs", name); log.status == 0 {
		s.logs[name] = log.output
	}
	docker(t, 0, "rm", "-f", "-v", name)
	return s.logs[name]
}

// down removes every container, the database and the network of this stack, by their name prefix. It needs no *testing.T,
// so an interrupted run can call it too. It is best effort: what it cannot remove stays for the next cleanup by prefix.
func (s *dockerStack) down() {
	for id := range strings.FieldsSeq(dockerQuiet("ps", "-aq", "--filter", "name=^/"+s.id+"-")) {
		dockerQuiet("rm", "-f", "-v", id)
	}
	dockerQuiet("network", "rm", s.network)
}

// dockerQuiet runs `docker args...` and returns its output; it ignores every failure.
func dockerQuiet(args ...string) string {
	cmd := exec.CommandContext(context.Background(), "docker")
	cmd.Args = append(cmd.Args, args...)
	out, _ := cmd.CombinedOutput()
	return string(out)
}

// requireImage fails the test with a clear message when image is not in the local Docker image store.
func requireImage(t testing.TB, variable, image string) {
	t.Helper()
	if docker(t, 0, "image", "inspect", image).status != 0 {
		t.Fatalf("%s=%s is not a local image: build it or `docker pull` it first.", variable, image)
	}
}
