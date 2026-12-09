package sieve

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// From ownmail internal/mail/rules/rules.go and internal/mail/config/rules.go
// (67b3447), adapted: only the out-of-office reply (no forwarding or
// filters), OwnBridge's own script name and settings marker, the reply
// text in Sieve's multi-line form, :addresses from the account's
// identities, CRLF line ends, and the decision what to do with the
// scripts already on the server (ManageSieve instead of OwnMail's store).
//
// The script is the only state: its settings travel in it as JSON on one
// comment line, and the script counts as OwnBridge's only while it is
// exactly what those settings generate. A script changed elsewhere, or
// another active script, is "written by hand" and never replaced.
//
// Turning the reply off keeps the script (with the reply removed from it
// and its settings cleared, as OwnMail does) and deactivates it: an
// active script of OwnBridge is the only active one, and with the reply
// off it has nothing left to do. Turning it on again rewrites and
// activates it.

// ScriptName is the name of OwnBridge's script on the server. Frozen: a
// new name would not find the scripts already written.
const ScriptName = "ownbridge"

// settingsTag starts the comment line with the settings. Frozen.
const settingsTag = "# ownbridge:settings "

// settingsVersion is the "v" of the settings line.
const settingsVersion = 1

const header = "# Out-of-office reply, written by OwnBridge. If you change this\n" +
	"# script elsewhere, OwnBridge shows it as written by hand and no\n" +
	"# longer changes it.\n"

// Limits of the settings (as OwnMail's).
const (
	MaxSubject   = 200     // characters
	MaxText      = 8 << 10 // bytes
	MinDays      = 1
	MaxDays      = 90
	DefaultDays  = 7
	MaxAddresses = 50
)

// Errors of reading and setting the reply.
var (
	// ErrHandWritten: the active script (or one named ScriptName) was not
	// written by OwnBridge; it is never replaced.
	ErrHandWritten = errors.New("the filters of this account were written in another program; change the out-of-office reply there")
	// ErrNoVacation: the server's Sieve has no vacation extension.
	ErrNoVacation = errors.New("the mail server does not offer out-of-office replies")
	// ErrNoDates: the server cannot compare dates, so a first or last
	// day cannot be set.
	ErrNoDates = errors.New("the mail server does not support first and last days for the out-of-office reply")
)

// InvalidError is a setting that is not valid; Msg is meant for people.
type InvalidError struct{ Msg string }

func (e *InvalidError) Error() string { return e.Msg }

func invalid(msg string) error { return &InvalidError{msg} }

// OutOfOffice is an account's out-of-office reply, with the fields and
// JSON names of OwnMail's get_out_of_office / set_out_of_office.
type OutOfOffice struct {
	Enabled bool `json:"enabled"`
	// On: enabled and within its days now (read only).
	On      bool   `json:"on"`
	Subject string `json:"subject,omitempty"`
	Text    string `json:"text,omitempty"`
	// Start and End are days (YYYY-MM-DD, inclusive) in Zone ("+hhmm");
	// "" is open. Zone "" means the server's time zone.
	Start string `json:"start,omitempty"`
	End   string `json:"end,omitempty"`
	Zone  string `json:"zone,omitempty"`
	// Days: a sender gets the reply at most once per this many days.
	Days int `json:"days,omitempty"`
	// HandWritten: the filters were written in another program; the
	// reply cannot be changed here (read only).
	HandWritten bool `json:"hand_written,omitempty"`
}

// stored is the settings line. Its field names are frozen.
type stored struct {
	V         int      `json:"v"`
	Enabled   bool     `json:"enabled"`
	Subject   string   `json:"subject"`
	Text      string   `json:"text"`
	Start     string   `json:"start,omitempty"`
	End       string   `json:"end,omitempty"`
	Zone      string   `json:"zone,omitempty"`
	Days      int      `json:"days"`
	Addresses []string `json:"addresses,omitempty"`
}

func (s stored) view(now time.Time) OutOfOffice {
	o := OutOfOffice{Enabled: s.Enabled, Subject: s.Subject, Text: s.Text, Start: s.Start, End: s.End, Zone: s.Zone, Days: s.Days}
	o.On = o.OnAt(now)
	return o
}

// OnAt tells whether the reply is on at now: enabled and now within its
// days (in Zone, UTC when there is none).
func (o OutOfOffice) OnAt(now time.Time) bool {
	if !o.Enabled {
		return false
	}
	loc := time.UTC
	if o.Zone != "" {
		if t, err := time.Parse("-0700", o.Zone); err == nil {
			loc = t.Location()
		}
	}
	today := now.In(loc).Format("2006-01-02")
	return (o.Start == "" || today >= o.Start) && (o.End == "" || today <= o.End)
}

// check validates and normalizes s; the error is an *InvalidError.
func check(s *stored) error {
	s.V = settingsVersion
	s.Subject = strings.TrimSpace(s.Subject)
	s.Text = strings.ReplaceAll(s.Text, "\r\n", "\n")
	if s.Days == 0 {
		s.Days = DefaultDays
	}
	switch {
	case !utf8.ValidString(s.Subject) || utf8.RuneCountInString(s.Subject) > MaxSubject || hasControl(s.Subject, false):
		return invalid("the subject must be one line of at most 200 characters")
	case !utf8.ValidString(s.Text) || len(s.Text) > MaxText:
		return invalid("the text must be at most 8 KB")
	case hasControl(s.Text, true):
		return invalid("the text contains control characters")
	case s.Enabled && strings.TrimSpace(s.Text) == "":
		return invalid("write the text of the reply")
	case s.Days < MinDays || s.Days > MaxDays:
		return invalid("reply at most once every 1 to 90 days")
	case !validDate(s.Start) || !validDate(s.End):
		return invalid("the dates must be like 2026-12-24")
	case s.Start != "" && s.End != "" && s.End < s.Start:
		return invalid("the last day is before the first day")
	case !validZone(s.Zone):
		return invalid("the time zone is not valid")
	case len(s.Addresses) > MaxAddresses:
		return invalid("too many addresses")
	}
	var addrs []string
	seen := map[string]bool{}
	for _, a := range s.Addresses {
		a = strings.TrimSpace(a)
		if !validAddress(a) {
			return invalid("an address of the account is not valid")
		}
		if k := strings.ToLower(a); !seen[k] {
			seen[k] = true
			addrs = append(addrs, a)
		}
	}
	s.Addresses = addrs
	return nil
}

// hasControl tells whether s has control characters (C0, DEL, C1, line
// and paragraph separators); text allows line feed and tab.
func hasControl(s string, text bool) bool {
	for _, r := range s {
		if text && (r == '\n' || r == '\t') {
			continue
		}
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) || r == 0x2028 || r == 0x2029 {
			return true
		}
	}
	return false
}

func validDate(d string) bool {
	if d == "" {
		return true
	}
	_, err := time.Parse("2006-01-02", d)
	return err == nil
}

func validZone(z string) bool {
	if z == "" {
		return true
	}
	if len(z) != 5 || (z[0] != '+' && z[0] != '-') {
		return false
	}
	for _, c := range z[1:] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return z[1:3] <= "23" && z[3:5] <= "59"
}

// validAddress accepts local@domain of printable characters without
// spaces, quotes or angle brackets (enough for :addresses, which only
// compares).
func validAddress(a string) bool {
	at := strings.LastIndexByte(a, '@')
	if at < 1 || at == len(a)-1 || len(a) > 254 || !utf8.ValidString(a) {
		return false
	}
	for _, r := range a {
		if !unicode.IsPrint(r) || unicode.IsSpace(r) || strings.ContainsRune(`"\<>,;()[]`, r) {
			return false
		}
	}
	return true
}

// Generate returns OwnBridge's script for o, replying for addresses (the
// account's identities; may be empty). o's read-only fields are ignored;
// the error is an *InvalidError.
func Generate(o OutOfOffice, addresses []string) (string, error) {
	s := stored{Enabled: o.Enabled, Subject: o.Subject, Text: o.Text, Start: o.Start, End: o.End, Zone: o.Zone,
		Days: o.Days, Addresses: addresses}
	if err := check(&s); err != nil {
		return "", err
	}
	return crlf(generate(s)), nil
}

// generate writes the script of checked settings with LF line ends.
func generate(s stored) string {
	data, err := json.Marshal(s)
	if err != nil {
		panic(err) // plain types only
	}
	var b strings.Builder
	b.WriteString(header)
	// JSON escapes every line break, so the settings stay one comment
	// line.
	b.WriteString(settingsTag)
	b.Write(data)
	b.WriteString("\n")
	if !s.Enabled {
		b.WriteString("\n# The reply is off.\n")
		return b.String()
	}
	dates := s.Start != "" || s.End != ""
	if dates {
		b.WriteString(`require ["vacation", "date", "relational"];` + "\n")
	} else {
		b.WriteString(`require "vacation";` + "\n")
	}
	b.WriteString("\n# Out-of-office\n")
	var conds []string
	zone := ""
	if s.Zone != "" {
		zone = ":zone " + sieveQuote(s.Zone) + " "
	}
	if s.Start != "" {
		conds = append(conds, "currentdate "+zone+`:value "ge" "date" `+sieveQuote(s.Start))
	}
	if s.End != "" {
		conds = append(conds, "currentdate "+zone+`:value "le" "date" `+sieveQuote(s.End))
	}
	// The handle changes with the reply, so a new reply reaches senders
	// who got the old one.
	h := sha256.Sum256([]byte(s.Subject + "\x00" + s.Text + "\x00" + s.Start))
	cmd := fmt.Sprintf("vacation :days %d", s.Days)
	if s.Subject != "" {
		cmd += " :subject " + sieveQuote(s.Subject)
	}
	if len(s.Addresses) > 0 {
		q := make([]string, len(s.Addresses))
		for i, a := range s.Addresses {
			q[i] = sieveQuote(a)
		}
		cmd += " :addresses [" + strings.Join(q, ", ") + "]"
	}
	cmd += " :handle " + sieveQuote("ooo-"+hex.EncodeToString(h[:6])) + " " + multiline(s.Text) + ";\n"
	switch len(conds) {
	case 0:
		b.WriteString(cmd)
	case 1:
		b.WriteString("if " + conds[0] + " {\n    " + cmd + "}\n")
	default:
		b.WriteString("if allof (" + strings.Join(conds, ",\n          ") + ") {\n    " + cmd + "}\n")
	}
	return b.String()
}

// sieveQuote writes a Sieve quoted string (RFC 5228 2.4.2): backslash
// and double quote escaped. Callers pass single lines.
func sieveQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// multiline writes text in Sieve's multi-line form (RFC 5228 2.4.2):
// "text:", the lines, a line ".". A line starting with "." gets another
// one (dot-stuffing), so no line of the text can end the string, and
// nothing inside it is an escape.
func multiline(text string) string {
	var b strings.Builder
	b.WriteString("text:\n")
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, ".") {
			b.WriteByte('.')
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteString(".\n")
	return b.String()
}

// crlf turns LF line ends into CRLF (RFC 5228 2.2).
func crlf(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }

// Parse reads the settings and addresses from a script of OwnBridge. ok
// is false when the script is not exactly what its settings generate
// (changed elsewhere, or not OwnBridge's at all). Line ends may be CRLF
// or LF; trailing blank space does not count. now is for On.
func Parse(script string, now time.Time) (o OutOfOffice, addresses []string, ok bool) {
	s, ok := parse(script)
	if !ok {
		return OutOfOffice{}, nil, false
	}
	return s.view(now), s.Addresses, true
}

func parse(script string) (stored, bool) {
	src := strings.TrimRight(strings.ReplaceAll(script, "\r\n", "\n"), " \t\r\n")
	i := strings.Index(src, "\n"+settingsTag)
	if i < 0 {
		return stored{}, false
	}
	line := src[i+1+len(settingsTag):]
	if j := strings.IndexByte(line, '\n'); j >= 0 {
		line = line[:j]
	}
	var s stored
	if err := json.Unmarshal([]byte(line), &s); err != nil || s.V != settingsVersion {
		return stored{}, false
	}
	// Only settings OwnBridge could have saved count: settings that
	// regenerate the script but would not pass the checks are not ours.
	before := s
	if err := check(&s); err != nil || !sameStored(before, s) {
		return stored{}, false
	}
	if strings.TrimRight(generate(s), "\n") != src {
		return stored{}, false
	}
	return s, true
}

func sameStored(a, b stored) bool {
	return slices.Equal(a.Addresses, b.Addresses) && a.V == b.V && a.Enabled == b.Enabled && a.Subject == b.Subject &&
		a.Text == b.Text && a.Start == b.Start && a.End == b.End && a.Zone == b.Zone && a.Days == b.Days
}

// --- On the server ---

// scripts is what the reply needs of a ManageSieve connection (*Client;
// tests use a fake).
type scripts interface {
	Caps() Caps
	ListScripts() ([]Script, error)
	GetScript(name string) (string, error)
	PutScript(name, content string) error
	SetActive(name string) error
}

// state is what is on the server.
type state struct {
	ours       bool // a script named ScriptName that OwnBridge wrote
	oursActive bool
	content    string
	settings   stored
	// foreign: another script is active, or the one named ScriptName was
	// changed elsewhere.
	foreign bool
}

func readState(st scripts) (state, error) {
	list, err := st.ListScripts()
	if err != nil {
		return state{}, err
	}
	var s state
	named := false
	for _, sc := range list {
		if sc.Active && sc.Name != ScriptName {
			s.foreign = true
		}
		if sc.Name == ScriptName {
			named = true
			s.oursActive = sc.Active
		}
	}
	if !named {
		return s, nil
	}
	content, err := st.GetScript(ScriptName)
	if err != nil {
		return state{}, err
	}
	set, ok := parse(content)
	if !ok {
		s.foreign = true
		return s, nil
	}
	s.ours, s.content, s.settings = true, content, set
	return s, nil
}

// OutOfOffice reads the account's out-of-office reply. When the active
// script is not OwnBridge's, the result is only HandWritten: true (what
// such a script does is not interpreted). OwnBridge's script that is not
// active is reported as off, with its other settings.
func (c *Client) OutOfOffice(now time.Time) (OutOfOffice, error) { return readOutOfOffice(c, now) }

func readOutOfOffice(st scripts, now time.Time) (OutOfOffice, error) {
	s, err := readState(st)
	if err != nil {
		return OutOfOffice{}, err
	}
	switch {
	case s.foreign:
		return OutOfOffice{HandWritten: true}, nil
	case !s.ours:
		return OutOfOffice{}, nil
	}
	set := s.settings
	if !s.oursActive {
		set.Enabled = false
	}
	return set.view(now), nil
}

// SetOutOfOffice turns the reply on (in.Enabled, with its text and
// optional days) or off, replying for addresses (the account's
// identities). With no active script, OwnBridge's script is written and
// activated; OwnBridge's own script is rewritten; any other active
// script is never touched (ErrHandWritten). Turning it on needs the
// vacation extension (ErrNoVacation) and, with days, date and relational
// (ErrNoDates). Invalid settings are an *InvalidError. It returns the
// reply as it now is.
func (c *Client) SetOutOfOffice(in OutOfOffice, addresses []string, now time.Time) (OutOfOffice, error) {
	return setOutOfOffice(c, in, addresses, now)
}

func setOutOfOffice(st scripts, in OutOfOffice, addresses []string, now time.Time) (OutOfOffice, error) {
	set := stored{Enabled: in.Enabled, Subject: in.Subject, Text: in.Text, Start: in.Start, End: in.End, Zone: in.Zone,
		Days: in.Days, Addresses: addresses}
	if !in.Enabled {
		// As OwnMail: off clears the settings.
		set = stored{}
	}
	if err := check(&set); err != nil {
		return OutOfOffice{}, err
	}
	if in.Enabled {
		caps := st.Caps()
		if !caps.Has("vacation") {
			return OutOfOffice{}, ErrNoVacation
		}
		if (set.Start != "" || set.End != "") && (!caps.Has("date") || !caps.Has("relational")) {
			return OutOfOffice{}, ErrNoDates
		}
	}
	s, err := readState(st)
	if err != nil {
		return OutOfOffice{}, err
	}
	if s.foreign {
		return OutOfOffice{}, ErrHandWritten
	}
	script := crlf(generate(set))
	if !in.Enabled {
		if !s.ours {
			return OutOfOffice{}, nil // nothing to turn off
		}
		if s.content != script {
			if err := st.PutScript(ScriptName, script); err != nil {
				return OutOfOffice{}, err
			}
		}
		if s.oursActive {
			if err := st.SetActive(""); err != nil {
				return OutOfOffice{}, err
			}
		}
		return set.view(now), nil
	}
	if !s.ours || s.content != script {
		if err := st.PutScript(ScriptName, script); err != nil {
			return OutOfOffice{}, err
		}
	}
	if !s.oursActive {
		if err := st.SetActive(ScriptName); err != nil {
			return OutOfOffice{}, err
		}
	}
	return set.view(now), nil
}
