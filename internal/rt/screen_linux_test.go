//go:build linux

package rt

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Runs a real screen session: restart after a failure, .env, log, and a stop
// that also ends a process ignoring the hangup.
func TestScreenLive(t *testing.T) {
	for _, tool := range []string{"screen", "pgrep", "pkill"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is missing")
		}
	}
	dir := t.TempDir()
	ScreenLogDir = filepath.Join(dir, "log")
	cur := filepath.Join(dir, "current")
	os.MkdirAll(cur, 0o755)
	script := `echo "started $GREETING"
echo x >> runs
if [ "$(wc -l < runs)" -lt 2 ]; then exit 1; fi
trap '' HUP
echo $$ > pid
exec sleep 300
`
	if err := os.WriteFile(filepath.Join(cur, "start.sh"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	env := filepath.Join(dir, ".env")
	os.WriteFile(env, []byte("GREETING=\"hello there\"\n"), 0o600)

	name := fmt.Sprintf("werft-test-%d", os.Getpid())
	c := Context{
		App:      name,
		Current:  cur,
		Shared:   filepath.Join(dir, "shared"),
		Manifest: screenManifest(t, "    session: "+name+"\n    restart_sec: 1\n"),
		EnvFile:  env,
	}
	s := Screen{}
	if err := s.Apply(c); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(filepath.Join(cur, "start.sh")); fi.Mode()&0o100 == 0 {
		t.Error("Apply makes start.sh executable")
	}
	if err := s.Start(c); err != nil {
		t.Fatal(err)
	}
	defer s.Stop(c)

	pidFile := filepath.Join(cur, "pid")
	waitFor(t, "the second run", 10*time.Second, func() bool { _, err := os.Stat(pidFile); return err == nil })
	if got := s.Status(c); got != "running" {
		t.Errorf("status: %s", got)
	}
	// screen writes the log every second, not every ten (the default).
	waitFor(t, "the log", 3*time.Second, func() bool {
		b, _ := os.ReadFile(ScreenLog(c))
		return strings.Contains(string(b), "exited with code 1") && strings.Count(string(b), "started hello there") == 2
	})

	b, _ := os.ReadFile(pidFile)
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if err := s.Start(c); err != nil {
		t.Errorf("a second start is a no-op: %v", err)
	}
	if err := s.Stop(c); err != nil {
		t.Fatal(err)
	}
	if got := s.Status(c); got != "stopped" {
		t.Errorf("status after stop: %s", got)
	}
	if syscall.Kill(pid, 0) == nil {
		t.Errorf("process %d ignored the hangup and is still running", pid)
		syscall.Kill(pid, syscall.SIGKILL)
	}
}

func waitFor(t *testing.T, what string, limit time.Duration, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("waited %s in vain for %s", limit, what)
}
