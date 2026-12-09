package control

// From ownmail internal/control/texts_test.go and internal/textcode
// (67b3447), adapted: the collecting is part of this test (OwnBridge has no
// textcode package); it also reads internal/api's writeError, the consent
// errors of internal/oauth, the codes of the connection test in
// internal/remote and the actions of the activity log.

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

var updateTexts = flag.Bool("update-texts", false, "rewrite the web's lists of server texts")

// The web's lists, relative to this package.
const (
	apiTextsFile   = "../../web/src/shared/servertexts/api.json"
	checkTextsFile = "../../web/src/shared/servertexts/checks.json"
	actionsFile    = "../../web/src/shared/servertexts/actions.json"
)

// checkTexts are the results of a connection test (internal/remote's Code*
// constants, without "ok") in English, for the web's list: the web words
// them in the person's language. TestServerTexts fails when a code is
// added to internal/remote without a text here.
var checkTexts = map[string]string{
	"auth":              "the server did not accept the user name or password",
	"blocked_address":   "the server is in a private or local network, which OwnBridge may not connect to",
	"cert_pin_mismatch": "the server shows another certificate than the one you trusted",
	"cert_untrusted":    "the server's certificate is not valid for this server name or not signed by a known authority",
	"connect":           "no connection to the server could be made, or it broke off",
	"dns":               "the server name could not be found",
	"not_found":         "no calendars or address books were found at this address",
	"protocol":          "the server did not answer like a mail, calendar or contacts server",
	"starttls_missing":  "the server does not offer a secure connection on this port",
	"timeout":           "the server did not answer in time",
	"tls":               "a secure connection could not be set up",
	"too_large":         "the server sent more than OwnBridge accepts",
}

// TestServerTexts keeps the web's lists of server texts current
// (web/src/shared/servertexts): every error code of the web API with its
// English text, every result of a connection test, and every action of the
// activity log, so the web can check its catalogs word each one with the
// same values. Run it with -update-texts after changing one.
func TestServerTexts(t *testing.T) {
	texts, err := collect(".", false, call{Func: "coded", Code: 1, Text: 2})
	if err != nil {
		t.Fatal(err)
	}
	api, err := collect("../api", false, call{Func: "writeError", Code: 2, Text: 3})
	if err != nil {
		t.Fatal(err)
	}
	for code, text := range api {
		if old, ok := texts[code]; ok && old != text {
			t.Errorf("code %s has two texts: %q (internal/control) and %q (internal/api)", code, old, text)
		}
		texts[code] = text
	}
	// The consent screen's own answers (internal/oauth). Codes that
	// internal/control or internal/api send already keep their text there;
	// answers with a JSON example are for programmers, not people.
	oauth, err := collect("../oauth", true, call{Func: "apiError", Code: 2, Text: 3})
	if err != nil {
		t.Fatal(err)
	}
	for code, text := range oauth {
		if _, ok := texts[code]; !ok && !strings.Contains(text, `{"`) {
			texts[code] = text
		}
	}
	if err := syncFile(apiTextsFile, texts, *updateTexts); err != nil {
		t.Fatal(err)
	}

	codes, err := remoteCodes("../remote")
	if err != nil {
		t.Fatal(err)
	}
	checks := map[string]string{}
	for _, code := range codes {
		text, ok := checkTexts[code]
		if !ok {
			t.Errorf("internal/remote's code %q has no text in checkTexts", code)
		}
		checks[code] = text
	}
	for code := range checkTexts {
		if !slices.Contains(codes, code) {
			t.Errorf("checkTexts has %q, which internal/remote does not send", code)
		}
	}
	if err := syncFile(checkTextsFile, checks, *updateTexts); err != nil {
		t.Fatal(err)
	}

	// record passes its action on to recordFor, so loose.
	recorded, err := collect(".", true, call{Func: "record", Code: 2, Text: 2}, call{Func: "recordFor", Code: 3, Text: 3})
	if err != nil {
		t.Fatal(err)
	}
	actions := make([]string, 0, len(recorded))
	for a := range recorded {
		actions = append(actions, a)
	}
	sort.Strings(actions)
	if err := syncFile(actionsFile, actions, *updateTexts); err != nil {
		t.Fatal(err)
	}
}

func TestCodedFillsValues(t *testing.T) {
	e := coded(Invalid, "slug_invalid", `"{slug}" is not valid; like {slug}-2`, "slug", "x")
	if e.Msg != `"x" is not valid; like x-2` || e.Code != "slug_invalid" || e.Params["slug"] != "x" {
		t.Fatalf("got %+v", e)
	}
	if e := coded(Conflict, "a", "text"); e.Params != nil {
		t.Fatalf("params without values: %v", e.Params)
	}
}

// call names a function whose calls carry a code and its English text, and
// at which argument each is.
type call struct {
	Func       string
	Code, Text int
}

// collect reads the Go files of dir (without tests) and returns the English
// text of every code passed to one of calls. Code and text must be string
// literals or string constants of the package (loose skips calls where
// they are not); a code with two different texts is an error.
func collect(dir string, loose bool, calls ...call) (map[string]string, error) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, dir, func(fi os.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, 0)
	if err != nil {
		return nil, err
	}
	var files []*ast.File
	for _, p := range pkgs {
		for _, f := range p.Files {
			files = append(files, f)
		}
	}
	consts := stringConsts(files)
	want := map[string]call{}
	for _, c := range calls {
		want[c.Func] = c
	}
	out := map[string]string{}
	var problems []string
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			ce, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			var id *ast.Ident
			switch fn := ce.Fun.(type) {
			case *ast.Ident:
				id = fn
			case *ast.SelectorExpr:
				// A method, like s.record(…).
				id = fn.Sel
			default:
				return true
			}
			c, ok := want[id.Name]
			if !ok || len(ce.Args) <= max(c.Code, c.Text) {
				return true
			}
			pos := fset.Position(ce.Pos())
			code, ok1 := literal(ce.Args[c.Code], consts)
			text, ok2 := literal(ce.Args[c.Text], consts)
			if !ok1 || !ok2 {
				if !loose {
					problems = append(problems, fmt.Sprintf("%s: the code and text of %s must be written out", pos, id.Name))
				}
				return true
			}
			if old, ok := out[code]; ok && old != text {
				problems = append(problems, fmt.Sprintf("%s: code %s has two texts: %q and %q", pos, code, old, text))
				return true
			}
			out[code] = text
			return true
		})
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return nil, fmt.Errorf("%s", strings.Join(problems, "\n"))
	}
	return out, nil
}

// stringConsts are the string constants declared in files.
func stringConsts(files []*ast.File) map[string]string {
	consts := map[string]string{}
	for _, f := range files {
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.CONST {
				continue
			}
			for _, s := range g.Specs {
				vs := s.(*ast.ValueSpec)
				for i, n := range vs.Names {
					if i < len(vs.Values) {
						if v, ok := literal(vs.Values[i], nil); ok {
							consts[n.Name] = v
						}
					}
				}
			}
		}
	}
	return consts
}

// remoteCodes are the values of the Code* constants of the package in dir,
// without CodeOK: the results of a connection test that failed.
func remoteCodes(dir string) ([]string, error) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, dir, func(fi os.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, 0)
	if err != nil {
		return nil, err
	}
	var files []*ast.File
	for _, p := range pkgs {
		for _, f := range p.Files {
			files = append(files, f)
		}
	}
	var out []string
	for name, v := range stringConsts(files) {
		if strings.HasPrefix(name, "Code") && name != "CodeOK" {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no Code constants in %s", dir)
	}
	sort.Strings(out)
	return out, nil
}

// literal is the value of a string literal, a constant of consts, or a
// concatenation of those.
func literal(e ast.Expr, consts map[string]string) (string, bool) {
	switch v := e.(type) {
	case *ast.BasicLit:
		if v.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(v.Value)
		return s, err == nil
	case *ast.Ident:
		s, ok := consts[v.Name]
		return s, ok
	case *ast.BinaryExpr:
		if v.Op != token.ADD {
			return "", false
		}
		a, ok1 := literal(v.X, consts)
		b, ok2 := literal(v.Y, consts)
		return a + b, ok1 && ok2
	case *ast.ParenExpr:
		return literal(v.X, consts)
	}
	return "", false
}

// syncFile compares v, as indented JSON, with the file at path and
// rewrites it when update is set. The file is what the web checks its
// catalogs against.
func syncFile(path string, v any, update bool) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	if update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		return os.WriteFile(path, buf.Bytes(), 0o644)
	}
	have, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(have, buf.Bytes()) {
		return fmt.Errorf("%s is not up to date: run go test ./internal/control -run TestServerTexts -update-texts", path)
	}
	return nil
}
