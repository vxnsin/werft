package manifest

import "testing"

func TestScreenValidate(t *testing.T) {
	m, err := Parse([]byte("schema: 1\nname: shop\nruntime:\n  type: screen\n  screen:\n    restart: sometimes\n    session: Shop_1\n"))
	if err != nil {
		t.Fatal(err)
	}
	fields := map[string]bool{}
	for _, p := range m.Validate() {
		fields[p.Field] = true
	}
	if !fields["runtime.screen.restart"] || !fields["runtime.screen.session"] {
		t.Errorf("problems: %v", m.Validate())
	}
	m, _ = Parse([]byte("schema: 1\nname: shop\nruntime:\n  type: screen\n"))
	if m.Runtime.Screen.Exec != "./start.sh" || m.Runtime.Screen.Restart != "on-failure" {
		t.Errorf("defaults: %+v", m.Runtime.Screen)
	}
}

func TestStartScript(t *testing.T) {
	for in, want := range map[string]string{
		"./start.sh":           "start.sh",
		"./start.sh --port 80": "start.sh",
		"start.sh":             "start.sh",
		"bash scripts/run.sh":  "scripts/run.sh",
		"bin/server":           "bin/server",
		"node server.js":       "",
		"/usr/bin/php artisan": "",
		"../outside.sh":        "",
		"{{ .cmd }}":           "",
	} {
		if got := StartScript(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
