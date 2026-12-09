package sieve

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/remote/remotetest"
)

var now = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func TestGenerateExample(t *testing.T) {
	script, err := Generate(OutOfOffice{Enabled: true, Subject: `Away "until" Jan`, Text: "Hello,\n.\n.hidden\nBack soon.",
		Start: "2026-12-24", End: "2027-01-06", Zone: "+0100", Days: 3}, []string{"ann@example.org", "Ann@Example.org", "a.b@example.org"})
	if err != nil {
		t.Fatal(err)
	}
	want := "# Out-of-office reply, written by OwnBridge. If you change this\r\n" +
		"# script elsewhere, OwnBridge shows it as written by hand and no\r\n" +
		"# longer changes it.\r\n" +
		`# ownbridge:settings {"v":1,"enabled":true,"subject":"Away \"until\" Jan","text":"Hello,\n.\n.hidden\nBack soon.","start":"2026-12-24","end":"2027-01-06","zone":"+0100","days":3,"addresses":["ann@example.org","a.b@example.org"]}` + "\r\n" +
		`require ["vacation", "date", "relational"];` + "\r\n" +
		"\r\n" +
		"# Out-of-office\r\n" +
		`if allof (currentdate :zone "+0100" :value "ge" "date" "2026-12-24",` + "\r\n" +
		`          currentdate :zone "+0100" :value "le" "date" "2027-01-06") {` + "\r\n" +
		`    vacation :days 3 :subject "Away \"until\" Jan" :addresses ["ann@example.org", "a.b@example.org"] :handle "ooo-` +
		script[strings.Index(script, `"ooo-`)+5:strings.Index(script, `"ooo-`)+17] + `" text:` + "\r\n" +
		"Hello,\r\n" +
		"..\r\n" +
		"..hidden\r\n" +
		"Back soon.\r\n" +
		".\r\n" +
		";\r\n" +
		"}\r\n"
	if script != want {
		t.Fatalf("script:\n%s\nwant:\n%s", script, want)
	}
	o, addrs, ok := Parse(script, now)
	if !ok || !o.Enabled || o.On || o.Text != "Hello,\n.\n.hidden\nBack soon." || o.Days != 3 || len(addrs) != 2 {
		t.Fatalf("Parse = %+v %v %v", o, addrs, ok)
	}
	// LF line ends (a server that stores them so) are the same script.
	if _, _, ok := Parse(strings.ReplaceAll(script, "\r\n", "\n")+"\n\n", now); !ok {
		t.Fatal("LF script not recognised")
	}
}

func TestGenerateSimple(t *testing.T) {
	script, err := Generate(OutOfOffice{Enabled: true, Text: "Away."}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(script, "require \"vacation\";\r\n") || strings.Contains(script, ":subject") ||
		strings.Contains(script, ":addresses") || strings.Contains(script, "currentdate") || !strings.Contains(script, ":days 7 ") {
		t.Fatalf("script:\n%s", script)
	}
	off, err := Generate(OutOfOffice{}, nil)
	if err != nil || strings.Contains(off, "vacation ") || strings.Contains(off, "require") {
		t.Fatalf("off script %q, %v", off, err)
	}
	if o, _, ok := Parse(off, now); !ok || o.Enabled {
		t.Fatalf("off = %+v %v", o, ok)
	}
}

func TestGenerateInvalid(t *testing.T) {
	for _, o := range []OutOfOffice{
		{Enabled: true},
		{Enabled: true, Text: "x", Subject: "a\nb"},
		{Enabled: true, Text: "x", Subject: strings.Repeat("ä", 201)},
		{Enabled: true, Text: "x\ry"},
		{Enabled: true, Text: "x\x00"},
		{Enabled: true, Text: "x "},
		{Enabled: true, Text: strings.Repeat("x", MaxText+1)},
		{Enabled: true, Text: "x", Days: 91},
		{Enabled: true, Text: "x", Days: -1},
		{Enabled: true, Text: "x", Start: "2026-13-01"},
		{Enabled: true, Text: "x", Start: "2026-12-02", End: "2026-12-01"},
		{Enabled: true, Text: "x", Zone: "+2400"},
		{Enabled: true, Text: "x", Zone: "CET"},
		{Enabled: true, Text: "\xff"},
	} {
		var ie *InvalidError
		if _, err := Generate(o, nil); !errors.As(err, &ie) {
			t.Fatalf("%+v: err = %v", o, err)
		}
	}
	for _, a := range []string{"x", "@x", "a@", `a"b@x`, "a b@x", "a@x\r\ny@z", "<a@x>", "a@x, b@y"} {
		if _, err := Generate(OutOfOffice{Enabled: true, Text: "x"}, []string{a}); err == nil {
			t.Fatalf("address %q accepted", a)
		}
	}
}

func TestParseNotOurs(t *testing.T) {
	script, _ := Generate(OutOfOffice{Enabled: true, Text: "Away.", Subject: "Hi"}, nil)
	for name, s := range map[string]string{
		"hand":        "require \"vacation\";\r\nvacation \"Away\";\r\n",
		"edited":      strings.Replace(script, "Away.", "Away!", 1),
		"added":       script + "discard;\r\n",
		"prefix":      "discard;\r\n" + script,
		"settings":    strings.Replace(script, `"subject":"Hi"`, `"subject":"Ho"`, 1),
		"version":     strings.Replace(script, `{"v":1,`, `{"v":2,`, 1),
		"bad days":    strings.Replace(strings.Replace(script, `"days":7`, `"days":0`, 1), ":days 7", ":days 0", 1),
		"bad json":    strings.Replace(script, `{"v":1,`, `{"v":1`, 1),
		"empty":       "",
		"only marker": "\n" + settingsTag + "{}",
	} {
		if _, _, ok := Parse(s, now); ok {
			t.Errorf("%s: taken as ours", name)
		}
	}
}

func TestOnAt(t *testing.T) {
	o := OutOfOffice{Enabled: true, Start: "2026-12-21", End: "2026-12-22", Zone: "+1400"}
	// 2026-12-20 12:00 UTC is 2026-12-21 02:00 at +1400.
	if !o.OnAt(now) {
		t.Fatal("not on")
	}
	o.Zone = ""
	if o.OnAt(now) {
		t.Fatal("on in UTC")
	}
	if (OutOfOffice{Enabled: false}).OnAt(now) || !(OutOfOffice{Enabled: true}).OnAt(now) {
		t.Fatal("open dates")
	}
}

// --- A small Sieve lexer, to check what a server would read ---

type stok struct {
	kind string // ident, tag, number, string, punct
	s    string
}

// lexSieve tokenizes a script as RFC 5228 2 does: comments, quoted
// strings (a backslash quotes the next character), multi-line strings
// (dot-stuffed, ending with a line "."; each line ends with CRLF).
func lexSieve(src string) ([]stok, error) {
	var toks []stok
	i := 0
	for i < len(src) {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			i++
		case c == '#':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c == '/' && strings.HasPrefix(src[i:], "/*"):
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				return nil, errors.New("open comment")
			}
			i += end + 4
		case c == '"':
			var b strings.Builder
			i++
			for {
				if i >= len(src) {
					return nil, errors.New("open string")
				}
				if src[i] == '"' {
					i++
					break
				}
				if src[i] == '\\' {
					i++
					if i >= len(src) {
						return nil, errors.New("open string")
					}
				}
				b.WriteByte(src[i])
				i++
			}
			toks = append(toks, stok{"string", b.String()})
		case strings.HasPrefix(src[i:], "text:"):
			i += len("text:")
			for i < len(src) && (src[i] == ' ' || src[i] == '\t') {
				i++
			}
			if strings.HasPrefix(src[i:], "\r\n") {
				i += 2
			} else {
				return nil, errors.New("text: must end its line")
			}
			var b strings.Builder
			for {
				end := strings.Index(src[i:], "\r\n")
				if end < 0 {
					return nil, errors.New("open multi-line")
				}
				line := src[i : i+end]
				i += end + 2
				if line == "." {
					break
				}
				line = strings.TrimPrefix(line, ".")
				b.WriteString(line + "\r\n")
			}
			toks = append(toks, stok{"string", b.String()})
		case c == ':':
			j := i + 1
			for j < len(src) && (isLetter(src[j]) || src[j] == '_' || src[j] >= '0' && src[j] <= '9') {
				j++
			}
			toks = append(toks, stok{"tag", src[i+1 : j]})
			i = j
		case c >= '0' && c <= '9':
			j := i
			for j < len(src) && src[j] >= '0' && src[j] <= '9' {
				j++
			}
			toks = append(toks, stok{"number", src[i:j]})
			i = j
		case isLetter(c) || c == '_':
			j := i
			for j < len(src) && (isLetter(src[j]) || src[j] == '_' || src[j] >= '0' && src[j] <= '9') {
				j++
			}
			toks = append(toks, stok{"ident", src[i:j]})
			i = j
		case strings.ContainsRune("[](){},;", rune(c)):
			toks = append(toks, stok{"punct", string(c)})
			i++
		default:
			return nil, fmt.Errorf("unexpected %q", c)
		}
	}
	return toks, nil
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// checkScript verifies the script's commands are exactly what OwnBridge
// writes and the vacation arguments are subject and text.
func checkScript(t *testing.T, script string, set stored) {
	t.Helper()
	toks, err := lexSieve(script)
	if err != nil {
		t.Fatalf("lex: %v\n%s", err, script)
	}
	var idents []string
	vac := -1
	for i, tk := range toks {
		if tk.kind == "ident" {
			idents = append(idents, tk.s)
			if tk.s == "vacation" {
				vac = i
			}
		}
	}
	if !set.Enabled {
		if len(toks) != 0 {
			t.Fatalf("off script has commands: %v", toks)
		}
		return
	}
	wantIdents := []string{"require", "vacation"}
	switch {
	case set.Start != "" && set.End != "":
		wantIdents = []string{"require", "if", "allof", "currentdate", "currentdate", "vacation"}
	case set.Start != "" || set.End != "":
		wantIdents = []string{"require", "if", "currentdate", "vacation"}
	}
	if !slices.Equal(idents, wantIdents) {
		t.Fatalf("commands %v, want %v\n%s", idents, wantIdents, script)
	}
	args := map[string]stok{}
	j := vac + 1
	for ; toks[j].kind == "tag"; j++ {
		tag := toks[j].s
		j++
		if tag == "addresses" {
			var list []string
			for j++; toks[j].s != "]"; j++ {
				if toks[j].kind == "string" {
					list = append(list, toks[j].s)
				}
			}
			if !slices.Equal(list, set.Addresses) {
				t.Fatalf("addresses %v, want %v", list, set.Addresses)
			}
			continue
		}
		args[tag] = toks[j]
	}
	reason := toks[j]
	if toks[j+1].s != ";" {
		t.Fatalf("no ; after the reason")
	}
	wantReason := strings.ReplaceAll(set.Text, "\n", "\r\n") + "\r\n"
	if reason.kind != "string" || reason.s != wantReason {
		t.Fatalf("reason %q, want %q", reason.s, wantReason)
	}
	if set.Subject != "" && args["subject"].s != set.Subject {
		t.Fatalf("subject %q, want %q", args["subject"].s, set.Subject)
	}
	if args["days"].s != fmt.Sprint(set.Days) {
		t.Fatalf("days %q", args["days"].s)
	}
}

func FuzzGenerate(f *testing.F) {
	f.Add("Away", "Hello\n.\n..\nBye", "", "", "", 0, "a@b.c")
	f.Add(`"; discard; "`, "\"\n.\r\n.\ndiscard;\n", "2026-01-01", "2026-02-01", "+0100", 3, `x"y@z`)
	f.Add("\\", "text:\n.\n", "2026-01-01", "", "-0530", 90, "")
	f.Add("a\\\"", "}\n# x\n/*\n*/ \\\"", "", "2026-12-31", "", 1, "ä@ö.de")
	f.Fuzz(func(t *testing.T, subject, text, start, end, zone string, days int, addr string) {
		var addrs []string
		if addr != "" {
			addrs = []string{addr}
		}
		o := OutOfOffice{Enabled: true, Subject: subject, Text: text, Start: start, End: end, Zone: zone, Days: days}
		script, err := Generate(o, addrs)
		if err != nil {
			var ie *InvalidError
			if !errors.As(err, &ie) {
				t.Fatalf("err = %v", err)
			}
			return
		}
		set := stored{Enabled: true, Subject: subject, Text: text, Start: start, End: end, Zone: zone, Days: days, Addresses: addrs}
		if err := check(&set); err != nil {
			t.Fatal(err)
		}
		got, gotAddrs, ok := Parse(script, now)
		if !ok {
			t.Fatalf("not parsed back:\n%s", script)
		}
		want := set.view(now)
		if got != want || !slices.Equal(gotAddrs, set.Addresses) {
			t.Fatalf("got %+v %v, want %+v %v", got, gotAddrs, want, set.Addresses)
		}
		checkScript(t, script, set)
		if len(script) > MaxScript {
			t.Fatal("script too large")
		}
	})
}

// --- The decision on the server, with scripts in memory ---

type memScripts struct {
	caps    Caps
	scripts map[string]string
	active  string
	puts    int
}

func newMem(ext ...string) *memScripts {
	if ext == nil {
		ext = []string{"vacation", "date", "relational"}
	}
	return &memScripts{caps: Caps{Extensions: ext}, scripts: map[string]string{}}
}

func (m *memScripts) Caps() Caps { return m.caps }

func (m *memScripts) ListScripts() ([]Script, error) {
	var l []Script
	for n := range m.scripts {
		l = append(l, Script{Name: n, Active: n == m.active})
	}
	return l, nil
}

func (m *memScripts) GetScript(name string) (string, error) {
	s, ok := m.scripts[name]
	if !ok {
		return "", errors.New("no such script")
	}
	return s, nil
}

func (m *memScripts) PutScript(name, content string) error {
	m.puts++
	m.scripts[name] = content
	return nil
}

func (m *memScripts) SetActive(name string) error {
	if _, ok := m.scripts[name]; !ok && name != "" {
		return errors.New("no such script")
	}
	m.active = name
	return nil
}

func TestSetOutOfOfficeFresh(t *testing.T) {
	m := newMem()
	m.scripts["old"] = "keep;" // inactive, left alone
	o, err := readOutOfOffice(m, now)
	if err != nil || o != (OutOfOffice{}) {
		t.Fatalf("read = %+v, %v", o, err)
	}
	o, err = setOutOfOffice(m, OutOfOffice{Enabled: true, Text: "Away.", End: "2026-12-31"}, []string{"ann@example.org"}, now)
	if err != nil || !o.Enabled || !o.On || o.Days != DefaultDays {
		t.Fatalf("set = %+v, %v", o, err)
	}
	if m.active != ScriptName || m.scripts["old"] != "keep;" {
		t.Fatalf("active %q, scripts %v", m.active, m.scripts)
	}
	got, err := readOutOfOffice(m, now)
	if err != nil || got != o {
		t.Fatalf("read = %+v, %v; want %+v", got, err, o)
	}
	// The same again writes nothing.
	puts := m.puts
	if _, err := setOutOfOffice(m, OutOfOffice{Enabled: true, Text: "Away.", End: "2026-12-31"}, []string{"ann@example.org"}, now); err != nil || m.puts != puts {
		t.Fatalf("rewrote the same script: %v", err)
	}

	// Off: the script stays, without the reply, and is not active.
	o, err = setOutOfOffice(m, OutOfOffice{Enabled: false}, nil, now)
	if err != nil || o.Enabled || o.Text != "" {
		t.Fatalf("off = %+v, %v", o, err)
	}
	if m.active != "" || strings.Contains(m.scripts[ScriptName], "vacation ") {
		t.Fatalf("active %q, script %q", m.active, m.scripts[ScriptName])
	}
	if o, err = readOutOfOffice(m, now); err != nil || o.Enabled || o.HandWritten {
		t.Fatalf("read = %+v, %v", o, err)
	}
	// On again: activated again.
	if _, err := setOutOfOffice(m, OutOfOffice{Enabled: true, Text: "Back on."}, nil, now); err != nil || m.active != ScriptName {
		t.Fatalf("on again: %v, active %q", err, m.active)
	}
}

func TestOffWithoutScript(t *testing.T) {
	m := newMem()
	if o, err := setOutOfOffice(m, OutOfOffice{}, nil, now); err != nil || o.Enabled || len(m.scripts) != 0 {
		t.Fatalf("off = %+v, %v, %v", o, err, m.scripts)
	}
}

func TestInactiveOursReadsOff(t *testing.T) {
	m := newMem()
	if _, err := setOutOfOffice(m, OutOfOffice{Enabled: true, Text: "Away.", Subject: "Out"}, nil, now); err != nil {
		t.Fatal(err)
	}
	m.active = "" // deactivated in another program
	o, err := readOutOfOffice(m, now)
	if err != nil || o.Enabled || o.On || o.Subject != "Out" || o.HandWritten {
		t.Fatalf("read = %+v, %v", o, err)
	}
}

func TestHandWritten(t *testing.T) {
	cases := map[string]func(m *memScripts){
		"other active": func(m *memScripts) {
			m.scripts["roundcube"] = "require \"vacation\"; vacation \"x\";"
			m.active = "roundcube"
		},
		"ours edited": func(m *memScripts) {
			s, _ := Generate(OutOfOffice{Enabled: true, Text: "Away."}, nil)
			m.scripts[ScriptName] = s + "discard;\r\n"
			m.active = ScriptName
		},
		"name taken, inactive": func(m *memScripts) {
			m.scripts[ScriptName] = "keep;"
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			m := newMem()
			setup(m)
			before := fmt.Sprint(m.scripts, m.active)
			o, err := readOutOfOffice(m, now)
			if err != nil || o != (OutOfOffice{HandWritten: true}) {
				t.Fatalf("read = %+v, %v", o, err)
			}
			for _, in := range []OutOfOffice{{Enabled: true, Text: "x"}, {}} {
				if _, err := setOutOfOffice(m, in, nil, now); !errors.Is(err, ErrHandWritten) {
					t.Fatalf("set %+v: err = %v", in, err)
				}
			}
			if fmt.Sprint(m.scripts, m.active) != before || m.puts != 0 {
				t.Fatal("a script was changed")
			}
		})
	}
}

func TestMissingExtensions(t *testing.T) {
	m := newMem("fileinto")
	if _, err := setOutOfOffice(m, OutOfOffice{Enabled: true, Text: "x"}, nil, now); !errors.Is(err, ErrNoVacation) {
		t.Fatalf("err = %v", err)
	}
	m = newMem("vacation")
	if _, err := setOutOfOffice(m, OutOfOffice{Enabled: true, Text: "x", Start: "2026-12-24"}, nil, now); !errors.Is(err, ErrNoDates) {
		t.Fatalf("err = %v", err)
	}
	if _, err := setOutOfOffice(m, OutOfOffice{Enabled: true, Text: "x"}, nil, now); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m.scripts[ScriptName], "require \"vacation\";") {
		t.Fatal(m.scripts[ScriptName])
	}
	// Invalid settings fail before anything is read or written.
	var ie *InvalidError
	if _, err := setOutOfOffice(newMem(), OutOfOffice{Enabled: true}, nil, now); !errors.As(err, &ie) {
		t.Fatalf("err = %v", err)
	}
}

// Through the fake ManageSieve server: the client end to end.
func TestOutOfOfficeOverManageSieve(t *testing.T) {
	f := startFake(t, "starttls")
	f.set(func() { f.literalNames = true })
	c := dialFake(t, f)
	in := OutOfOffice{Enabled: true, Subject: "Weg", Text: "Bin weg.\n.\nGrüße", Start: "2026-12-01", Zone: "+0100", Days: 2}
	o, err := c.SetOutOfOffice(in, []string{"ann@example.org"}, now)
	if err != nil || !o.On {
		t.Fatalf("set = %+v, %v", o, err)
	}
	c2, err := Dial(t.Context(), remotetest.Guard(), f.creds())
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Logout()
	got, err := c2.OutOfOffice(now)
	if err != nil || got != o {
		t.Fatalf("read = %+v, %v; want %+v", got, err, o)
	}
	f.mu.Lock()
	active := f.active
	f.mu.Unlock()
	if active != ScriptName {
		t.Fatalf("active = %q", active)
	}
}
