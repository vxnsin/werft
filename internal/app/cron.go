package app

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/vxnsin/werft/internal/lock"
	"github.com/vxnsin/werft/internal/rt"
)

// werft keeps all of its cron entries in one file and writes it again from
// the state whenever something changes: @reboot and a watchdog for screen
// apps, and the schedules of apps that update through cron.

// DefaultCronFile is where FromEnv puts the cron entries.
const DefaultCronFile = "/etc/cron.d/werft"

const watchdog = "*/5 * * * *"

var cronFieldRe = regexp.MustCompile(`^[0-9A-Za-z*/,-]+$`)

// CronSchedule accepts a time like 02:00, @hourly, @daily, @weekly, @monthly
// or a cron expression with five fields such as "0 4 * * 1-5".
func CronSchedule(s string) (string, error) {
	s = strings.TrimSpace(s)
	if m := clockRe.FindStringSubmatch(s); m != nil {
		h, _ := strconv.Atoi(m[1])
		min, _ := strconv.Atoi(m[2])
		if h > 23 || min > 59 {
			return "", fmt.Errorf("%q is not a time", s)
		}
		return fmt.Sprintf("%d %d * * *", min, h), nil
	}
	switch s {
	case "hourly", "daily", "weekly", "monthly":
		return "@" + s, nil
	case "@hourly", "@daily", "@weekly", "@monthly":
		return s, nil
	case "":
		return "", errors.New("the schedule is empty")
	}
	fields := strings.Fields(s)
	if len(fields) != 5 {
		return "", fmt.Errorf("%q: use a time like 02:00 or five cron fields like \"0 4 * * 1-5\"", s)
	}
	for _, f := range fields {
		if !cronFieldRe.MatchString(f) {
			return "", fmt.Errorf("%q is not a cron field", f)
		}
	}
	return strings.Join(fields, " "), nil
}

// CronTab is the content of w.CronFile, "" when nothing needs cron.
func (w *Werft) CronTab() (string, error) {
	apps, err := w.Store.List()
	if err != nil {
		return "", err
	}
	boot := false
	var auto []string
	for _, a := range apps {
		if a.Runtime == "screen" {
			boot = true
		}
		if a.Auto.Cron() {
			auto = append(auto, fmt.Sprintf("%s root %s update %s --auto 2>&1 | logger -t werft-auto-%s",
				a.Auto.Schedule, w.Self, a.Name, a.Name))
		}
	}
	if !boot && len(auto) == 0 {
		return "", nil
	}
	var b strings.Builder
	b.WriteString("# Written by werft from its state. Changes by hand are lost;\n")
	b.WriteString("# use werft auto, werft start and werft stop instead.\n")
	b.WriteString("SHELL=/bin/sh\nPATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin\n\n")
	if boot {
		fmt.Fprintf(&b, "@reboot root %s boot 2>&1 | logger -t werft-boot\n", w.Self)
		fmt.Fprintf(&b, "%s root %s boot 2>&1 | logger -t werft-boot\n", watchdog, w.Self)
	}
	for _, l := range auto {
		b.WriteString(l + "\n")
	}
	return b.String(), nil
}

func (w *Werft) syncCron() error {
	if w.CronFile == "" {
		return nil
	}
	content, err := w.CronTab()
	if err != nil {
		return err
	}
	if content == "" {
		if err := os.Remove(w.CronFile); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if _, err := os.Stat(filepath.Dir(w.CronFile)); err != nil {
		return fmt.Errorf("%s is missing, is cron installed? apt install cron", filepath.Dir(w.CronFile))
	}
	if old, err := os.ReadFile(w.CronFile); err == nil && bytes.Equal(old, []byte(content)) {
		return nil
	}
	tmp := filepath.Join(filepath.Dir(w.CronFile), "."+filepath.Base(w.CronFile)+".tmp")
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, w.CronFile)
}

// syncCronWarn is for places where the actual work is done already.
func (w *Werft) syncCronWarn() {
	if err := w.syncCron(); err != nil {
		w.UI.Warn("cron: %v", err)
	}
}

// Boot starts every screen app that is not running, unless it was stopped
// with werft stop or another werft run holds it. cron calls this at boot and
// every few minutes, so it stays quiet when there is nothing to do.
func (w *Werft) Boot() error {
	apps, err := w.Store.List()
	if err != nil {
		return err
	}
	var errs []error
	for _, a := range apps {
		if a.Kind == "git" || a.Runtime != "screen" || a.Stopped {
			continue
		}
		lk, err := lock.Acquire(w.Store.AppDir(a.Name), a.Name)
		if err != nil {
			continue
		}
		m, err := w.releaseManifest(a.Name, a.Version)
		if err != nil {
			lk.Release()
			errs = append(errs, fmt.Errorf("%s: %w", a.Name, err))
			continue
		}
		c := w.rtContext(a.Name, m, w.data(a.Name, a.Version, a.All()))
		runtime := rt.Screen{}
		if runtime.Status(c) != "running" {
			st := w.UI.Step("start", runtimeLabel(a.Name, m))
			if err := runtime.Start(c); err != nil {
				errs = append(errs, w.fail(st, err))
			} else {
				st.OK("")
			}
		}
		lk.Release()
	}
	return errors.Join(errs...)
}

// Cron writes w.CronFile again from the state and shows what is in it.
func (w *Werft) Cron() error {
	if w.CronFile == "" {
		return errors.New("no cron file configured")
	}
	if err := w.syncCron(); err != nil {
		return err
	}
	content, err := w.CronTab()
	if err != nil {
		return err
	}
	if content == "" {
		w.UI.Printf("Nothing needs cron, %s is not there.\n", w.CronFile)
		return nil
	}
	w.UI.Printf("%s\n\n%s", w.CronFile, content)
	return nil
}
