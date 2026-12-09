package sieve

import (
	"bufio"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

// From ownmail internal/mail/managesieve/parse.go (67b3447), adapted: the
// server's command parser turned around into a client's response reader
// (OK/NO/BYE with response codes, data lines of strings and atoms,
// literals {n} and {n+} from the server), with the same kind of bounds.

// Bounds of what a server may send in one response.
const (
	// MaxLine bounds one line of a response (without literals); it is the
	// size of the read buffer.
	MaxLine = 8 << 10
	// MaxScript bounds a literal: one script, or anything else the server
	// sends as a literal.
	MaxScript = 256 << 10
	// maxTokens bounds the items of one logical line (literals included).
	maxTokens = 16
	// maxDataLines bounds the data lines before OK/NO/BYE (capabilities,
	// LISTSCRIPTS).
	maxDataLines = 1024
)

// Errors of the reader. They end the connection.
var (
	errLineTooLong    = errors.New("the server sent a line that is too long")
	errLiteralTooLong = errors.New("the server sent a script or text that is too large")
)

// protoError is a response that does not follow RFC 5804.
type protoError struct{ msg string }

func (e *protoError) Error() string { return "unexpected answer from the server: " + e.msg }

func bad(msg string) error { return &protoError{msg} }

// tokKind is the kind of one item of a response line.
type tokKind int

const (
	tAtom   tokKind = iota // OK, NO, BYE, ACTIVE, response code names, …
	tString                // quoted string or literal
	tLParen
	tRParen
)

type token struct {
	kind tokKind
	s    string
}

// reader reads responses. Its buffer size bounds a line.
type reader struct {
	r    *bufio.Reader
	line []byte
	pos  int
}

func newReader(r io.Reader) *reader { return &reader{r: bufio.NewReaderSize(r, MaxLine)} }

// readLine reads the next line without its line end.
func (p *reader) readLine() error {
	b, err := p.r.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return errLineTooLong
	}
	if err != nil {
		if err == io.EOF {
			return io.ErrUnexpectedEOF
		}
		return err
	}
	b = b[:len(b)-1]
	if n := len(b); n > 0 && b[n-1] == '\r' {
		b = b[:n-1]
	}
	p.line = append(p.line[:0], b...)
	p.pos = 0
	return nil
}

// readTokens reads one logical line: its items, following literals over
// several physical lines.
func (p *reader) readTokens() ([]token, error) {
	if err := p.readLine(); err != nil {
		return nil, err
	}
	var toks []token
	for {
		for p.pos < len(p.line) && p.line[p.pos] == ' ' {
			p.pos++
		}
		if p.pos == len(p.line) {
			if len(toks) == 0 {
				return nil, bad("empty line")
			}
			return toks, nil
		}
		if len(toks) == maxTokens {
			return nil, bad("too many items on one line")
		}
		t, err := p.readToken()
		if err != nil {
			return nil, err
		}
		toks = append(toks, t)
	}
}

func (p *reader) readToken() (token, error) {
	switch c := p.line[p.pos]; c {
	case '"':
		return p.quoted()
	case '{':
		return p.literal()
	case '(':
		p.pos++
		return token{kind: tLParen}, nil
	case ')':
		p.pos++
		return token{kind: tRParen}, nil
	}
	start := p.pos
	for p.pos < len(p.line) {
		c := p.line[p.pos]
		if c == ' ' || c == '(' || c == ')' || c == '"' || c == '{' || c < 0x20 || c == 0x7f {
			break
		}
		p.pos++
	}
	if p.pos == start {
		return token{}, bad("invalid character")
	}
	return token{kind: tAtom, s: string(p.line[start:p.pos])}, nil
}

// quoted reads a quoted string; only \" and \\ are escapes, and CR, LF
// and NUL cannot occur (RFC 5804 4).
func (p *reader) quoted() (token, error) {
	p.pos++ // "
	var b strings.Builder
	for p.pos < len(p.line) {
		c := p.line[p.pos]
		p.pos++
		switch c {
		case '"':
			return token{kind: tString, s: b.String()}, nil
		case '\\':
			if p.pos == len(p.line) || (p.line[p.pos] != '"' && p.line[p.pos] != '\\') {
				return token{}, bad("invalid escape in a string")
			}
			b.WriteByte(p.line[p.pos])
			p.pos++
		case 0, '\r':
			return token{}, bad("invalid character in a string")
		default:
			b.WriteByte(c)
		}
	}
	return token{}, bad("unterminated string")
}

// literal reads {n} or {n+} at the end of a line, the n octets after it
// and the next line, where the logical line goes on.
func (p *reader) literal() (token, error) {
	p.pos++ // {
	start := p.pos
	for p.pos < len(p.line) && p.line[p.pos] >= '0' && p.line[p.pos] <= '9' {
		p.pos++
	}
	digits := p.line[start:p.pos]
	if len(digits) == 0 || len(digits) > 10 {
		return token{}, bad("invalid literal")
	}
	if p.pos < len(p.line) && p.line[p.pos] == '+' {
		p.pos++
	}
	if p.pos != len(p.line)-1 || p.line[p.pos] != '}' {
		return token{}, bad("invalid literal")
	}
	n, err := strconv.ParseUint(string(digits), 10, 64)
	if err != nil {
		return token{}, bad("invalid literal")
	}
	if n > MaxScript {
		return token{}, errLiteralTooLong
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(p.r, buf); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return token{}, err
	}
	if err := p.readLine(); err != nil {
		return token{}, err
	}
	return token{kind: tString, s: string(buf)}, nil
}

// response is the end of an answer: OK, NO or BYE with an optional
// response code (its name upper-case, and its string argument) and text.
type response struct {
	kind    string // OK, NO, BYE
	code    string // NONEXISTENT, QUOTA/MAXSIZE, SASL, WARNINGS, …
	codeArg string
	text    string
}

// parseResponse reads toks as OK/NO/BYE; ok is false when they are a
// data line instead.
func parseResponse(toks []token) (response, bool, error) {
	if toks[0].kind != tAtom {
		return response{}, false, nil
	}
	kind := strings.ToUpper(toks[0].s)
	if kind != "OK" && kind != "NO" && kind != "BYE" {
		return response{}, false, bad("unknown answer")
	}
	r := response{kind: kind}
	rest := toks[1:]
	if len(rest) > 0 && rest[0].kind == tLParen {
		end := -1
		for i, t := range rest {
			if t.kind == tRParen {
				end = i
				break
			}
		}
		if end < 2 || rest[1].kind != tAtom {
			return response{}, false, bad("invalid response code")
		}
		r.code = strings.ToUpper(rest[1].s)
		for _, t := range rest[2:end] {
			if t.kind != tString && t.kind != tAtom {
				return response{}, false, bad("invalid response code")
			}
			if r.codeArg == "" {
				r.codeArg = t.s
			}
		}
		rest = rest[end+1:]
	}
	switch {
	case len(rest) == 1 && rest[0].kind == tString:
		r.text = rest[0].s
	case len(rest) != 0:
		return response{}, false, bad("invalid response")
	}
	return r, true, nil
}

// quote returns s as a quoted string. s must not contain CR, LF or NUL
// (validName and the callers check).
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// literalPlus returns s as a non-synchronizing literal ({n+} CRLF s), the
// form RFC 5804 requires from clients.
func literalPlus(s string) string {
	return "{" + strconv.Itoa(len(s)) + "+}\r\n" + s
}

// validName tells whether name can be a script name: 1 to 512 characters
// of valid UTF-8 without control characters (RFC 5804 1.6).
func validName(name string) bool {
	if name == "" || len(name) > 1024 || utf8.RuneCountInString(name) > 512 || !utf8.ValidString(name) {
		return false
	}
	for _, r := range name {
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) || r == 0x2028 || r == 0x2029 {
			return false
		}
	}
	return true
}
