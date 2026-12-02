package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vxnsin/werft/internal/state"
)

func TestCronSchedule(t *testing.T) {
	for in, want := range map[string]string{
		"02:00":         "0 2 * * *",
		"4:30":          "30 4 * * *",
		"daily":         "@daily",
		"@weekly":       "@weekly",
		"0 4 * * 1-5":   "0 4 * * 1-5",
		"*/15  * * * *": "*/15 * * * *",
	} {
		got, err := CronSchedule(in)
		if err != nil || got != want {
			t.Errorf("%q: got %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "25:00", "Mon..Fri 04:00", "0 4 * *", "0 4 * * 1; rm -rf /"} {
		if got, err := CronSchedule(bad); err == nil {
			t.Errorf("%q should fail, got %q", bad, got)
		}
	}
}

func TestCronFile(t *testing.T) {
	base := t.TempDir()
	w, out := testWerft(base)
	if err := os.MkdirAll(filepath.Dir(w.CronFile), 0o755); err != nil {
		t.Fatal(err)
	}
	save := func(a *state.App) {
		t.Helper()
		if err := w.Store.Save(a); err != nil {
			t.Fatal(err)
		}
	}
	save(&state.App{Name: "plain", Runtime: "systemd"})
	if err := w.syncCron(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(w.CronFile); !os.IsNotExist(err) {
		t.Fatal("without screen apps or cron schedules there is no cron file")
	}

	save(&state.App{Name: "shop", Runtime: "screen", Channel: "branch"})
	save(&state.App{Name: "tool", Runtime: "none", Channel: "tags"})
	if err := w.AutoSet([]string{"tool"}, "30 3 * * *", "minor", "cron"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	data, err := os.ReadFile(w.CronFile)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	for _, want := range []string{
		"PATH=/usr/local/sbin:",
		"@reboot root /usr/local/bin/werft boot 2>&1 | logger -t werft-boot\n",
		"*/5 * * * * root /usr/local/bin/werft boot",
		"30 3 * * * root /usr/local/bin/werft update tool --auto 2>&1 | logger -t werft-auto-tool\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("cron file does not contain %q:\n%s", want, got)
		}
	}
	if a, _ := w.Store.Load("tool"); !a.Auto.Cron() || a.Auto.Policy != "minor" {
		t.Errorf("state: %+v", a.Auto)
	}
	if w.DefaultVia() != "cron" {
		t.Error("once an app uses cron, cron is the default")
	}

	if err := w.AutoOff([]string{"tool"}); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(w.CronFile)
	if strings.Contains(string(data), "update tool") {
		t.Errorf("auto off leaves the line:\n%s", data)
	}
	if !strings.Contains(string(data), "@reboot") {
		t.Error("the screen app still needs @reboot")
	}
}

func TestBootSkipsStopped(t *testing.T) {
	w, _ := testWerft(t.TempDir())
	// A stopped screen app and a non-screen app: Boot must not touch either,
	// so it does not even need screen or a release on disk.
	w.Store.Save(&state.App{Name: "off", Runtime: "screen", Stopped: true})
	w.Store.Save(&state.App{Name: "svc", Runtime: "systemd"})
	if err := w.Boot(); err != nil {
		t.Fatal(err)
	}
}
