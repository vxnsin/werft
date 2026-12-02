package rt

import (
	"strings"
	"testing"

	"github.com/vxnsin/werft/internal/manifest"
)

func screenManifest(t *testing.T, extra string) *manifest.Manifest {
	t.Helper()
	m, err := manifest.Parse([]byte("schema: 1\nname: shop\nruntime:\n  type: screen\n  screen:\n" + extra))
	if err != nil {
		t.Fatal(err)
	}
	if ps := m.Validate(); len(ps) > 0 {
		t.Fatalf("%v", ps)
	}
	return m
}

func TestScreenScript(t *testing.T) {
	c := Context{
		App:      "shop",
		Current:  "/opt/werft/shop/current",
		Manifest: screenManifest(t, "    exec: ./start.sh --port {{ .port }}\n"),
		Data:     map[string]string{"port": "8080"},
		EnvFile:  "/etc/shop/.env",
	}
	s, err := ScreenScript(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"if [ -r '/etc/shop/.env' ]; then set -a; . '/etc/shop/.env'; set +a; fi\n",
		"while :; do\n  cd '/opt/werft/shop/current' || exit 1\n  ./start.sh --port 8080\n  code=$?\n",
		`[ "$code" -eq 0 ] && exit 0`,
		"sleep 5\ndone\n",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("script does not contain %q:\n%s", want, s)
		}
	}

	c.Manifest = screenManifest(t, "    restart: always\n    restart_sec: 2\n")
	s, _ = ScreenScript(c)
	if strings.Contains(s, `-eq 0 ] && exit 0`) || !strings.Contains(s, "./start.sh\n") || !strings.Contains(s, "sleep 2") {
		t.Errorf("restart: always:\n%s", s)
	}

	c.Manifest, c.EnvFile = screenManifest(t, "    restart: \"no\"\n"), ""
	s, _ = ScreenScript(c)
	if s != "cd '/opt/werft/shop/current' || exit 1\n./start.sh\n" {
		t.Errorf("restart: no:\n%q", s)
	}
}

func TestFindSession(t *testing.T) {
	ls := "There are screens on:\n" +
		"\t4711.shop-old\t(12/02/2026 10:00:00 AM)\t(Detached)\n" +
		"\t4712.shop\t(12/02/2026 10:00:01 AM)\t(Detached)\n" +
		"\t4000.tool\t(Dead ???)\n" +
		"3 Sockets in /run/screen/S-root.\n"
	if got := FindSession(ls, "shop"); got != "4712.shop" {
		t.Errorf("shop: %q", got)
	}
	if got := FindSession(ls, "tool"); got != "" {
		t.Errorf("a dead session does not count: %q", got)
	}
	if got := FindSession("No Sockets found in /run/screen/S-root.\n", "shop"); got != "" {
		t.Errorf("no sessions: %q", got)
	}
}
