package rt

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/vxnsin/werft/internal/manifest"
)

// ScreenLogDir holds the output of screen sessions. It is not below
// /var/lib/werft because a session may run as a user without access there.
var ScreenLogDir = "/var/log/werft"

// Start waits this long before it checks that the session is still there,
// Stop at most this long for the processes to end.
var (
	ScreenStartWait = 700 * time.Millisecond
	ScreenStopWait  = 10 * time.Second
)

const screenLogMax = 10 << 20

type Screen struct{}

func SessionName(c Context) string {
	if s := c.Manifest.Runtime.Screen.Session; s != "" {
		return s
	}
	return c.App
}

func ScreenLog(c Context) string {
	return filepath.Join(ScreenLogDir, SessionName(c)+".log")
}

// screen runs as the configured user, otherwise root would not see the session.
func screen(c Context, args ...string) (string, error) {
	if u := c.Manifest.Runtime.Screen.User; u != "" {
		return command("runuser", append([]string{"-u", u, "--", "screen"}, args...)...)
	}
	return command("screen", args...)
}

// sessionID is "1234.name" from screen -ls, or "" without a session.
func sessionID(c Context) string {
	// screen -ls exits with 1 even when it lists sessions, so only the output counts.
	out, _ := screen(c, "-ls")
	return FindSession(out, SessionName(c))
}

// FindSession picks the session called name out of screen -ls. Dead
// sessions do not count.
func FindSession(ls, name string) string {
	for _, line := range strings.Split(ls, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || strings.Contains(line, "(Dead") {
			continue
		}
		pid, n, ok := strings.Cut(f[0], ".")
		if !ok || n != name {
			continue
		}
		if _, err := strconv.Atoi(pid); err == nil {
			return f[0]
		}
	}
	return ""
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ScreenScript is the sh script that runs inside the session: load the .env
// file, change into current and run the start command, again if restart says so.
func ScreenScript(c Context) (string, error) {
	sc := c.Manifest.Runtime.Screen
	cmd, err := render(sc.Exec, c)
	if err != nil {
		return "", fmt.Errorf("runtime.screen.exec: %w", err)
	}
	var b strings.Builder
	if c.EnvFile != "" {
		env := shellQuote(c.EnvFile)
		fmt.Fprintf(&b, "if [ -r %s ]; then set -a; . %s; set +a; fi\n", env, env)
	}
	dir := shellQuote(c.Current)
	if sc.Restart == "no" {
		fmt.Fprintf(&b, "cd %s || exit 1\n%s\n", dir, cmd)
		return b.String(), nil
	}
	fmt.Fprintf(&b, "while :; do\n  cd %s || exit 1\n  %s\n  code=$?\n", dir, cmd)
	fmt.Fprintf(&b, "  echo \"werft: %s exited with code $code\"\n", c.App)
	if sc.Restart == "on-failure" {
		b.WriteString("  [ \"$code\" -eq 0 ] && exit 0\n")
	}
	fmt.Fprintf(&b, "  sleep %d\ndone\n", sc.RestartSec)
	return b.String(), nil
}

func (Screen) Apply(c Context) error {
	if _, err := exec.LookPath("screen"); err != nil {
		return fmt.Errorf("runtime screen needs screen: apt install screen")
	}
	sc := c.Manifest.Runtime.Screen
	if sc.User != "" {
		if err := EnsureUser(sc.User); err != nil {
			return err
		}
		if _, err := os.Stat(c.Shared); err == nil {
			if _, err := command("chown", "-R", sc.User+":"+sc.User, c.Shared); err != nil {
				return err
			}
		}
	}
	// git keeps the executable bit, a zip download or a Windows checkout does not.
	if f := manifest.StartScript(sc.Exec); f != "" {
		p := filepath.Join(c.Current, filepath.FromSlash(f))
		if fi, err := os.Stat(p); err == nil && fi.Mode()&0o111 == 0 {
			if err := os.Chmod(p, fi.Mode()|0o755); err != nil {
				return err
			}
		}
	}
	return nil
}

func prepareScreenLog(c Context) (string, error) {
	if err := os.MkdirAll(ScreenLogDir, 0o755); err != nil {
		return "", err
	}
	path := ScreenLog(c)
	if fi, err := os.Stat(path); err == nil && fi.Size() > screenLogMax {
		os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		return "", err
	}
	f.Close()
	if u := c.Manifest.Runtime.Screen.User; u != "" {
		if _, err := command("chown", u+":"+u, path); err != nil {
			return "", err
		}
	}
	return path, nil
}

func (Screen) Start(c Context) error {
	if sessionID(c) != "" {
		return nil
	}
	screen(c, "-wipe")
	script, err := ScreenScript(c)
	if err != nil {
		return err
	}
	log, err := prepareScreenLog(c)
	if err != nil {
		return err
	}
	rc, err := writeScreenRC()
	if err != nil {
		return err
	}
	name := SessionName(c)
	if _, err := screen(c, "-c", rc, "-dmS", name, "-L", "-Logfile", log, "sh", "-c", script); err != nil {
		return err
	}
	time.Sleep(ScreenStartWait)
	if sessionID(c) == "" {
		return fmt.Errorf("the screen session %s ended right away, see werft logs %s", name, c.App)
	}
	return nil
}

// screenRC replaces ~/.screenrc for werft's sessions. The flush has to be set
// before the session starts; set later with -X, the first 10 second timer
// still runs and the first lines show up late.
const screenRC = "# Written by werft for its screen sessions.\nlogfile flush 1\n"

func writeScreenRC() (string, error) {
	path := filepath.Join(ScreenLogDir, ".screenrc")
	if old, err := os.ReadFile(path); err == nil && string(old) == screenRC {
		return path, nil
	}
	if err := os.WriteFile(path, []byte(screenRC), 0o644); err != nil {
		return "", err
	}
	return path, os.Chmod(path, 0o644)
}

// Stop ends the session and then everything that was started in it, also
// processes that ignore the hangup screen sends.
func (Screen) Stop(c Context) error {
	id := sessionID(c)
	if id == "" {
		return nil
	}
	pid, _, _ := strings.Cut(id, ".")
	shells, _ := command("pgrep", "-P", pid)
	if _, err := screen(c, "-S", id, "-X", "quit"); err != nil {
		return err
	}
	var sids []string
	for _, s := range lines(shells) {
		sids = append(sids, strings.TrimSpace(s))
	}
	deadline := time.Now().Add(ScreenStopWait)
	signal := "-TERM"
	for {
		left := false
		for _, sid := range sids {
			if _, err := command("pgrep", "-s", sid); err == nil {
				left = true
				command("pkill", signal, "-s", sid)
			}
		}
		if !left && sessionID(c) == "" {
			return nil
		}
		if time.Now().After(deadline) {
			if signal == "-KILL" {
				return fmt.Errorf("processes of the screen session %s are still running", id)
			}
			signal, deadline = "-KILL", time.Now().Add(2*time.Second)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (s Screen) Restart(c Context) error {
	if err := s.Stop(c); err != nil {
		return err
	}
	return s.Start(c)
}

func (Screen) Status(c Context) string {
	if sessionID(c) != "" {
		return "running"
	}
	return "stopped"
}

func (Screen) Logs(c Context, follow bool, n int) error {
	args := []string{"-n", strconv.Itoa(n)}
	if follow {
		args = append(args, "-F")
	}
	return passthrough("tail", append(args, ScreenLog(c))...)
}

func (s Screen) Remove(c Context) error {
	return s.Stop(c)
}
