package jmap

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

// Invocation is one method call: [name, arguments, call id].
type Invocation struct {
	Name string
	Args any // marshalled to a JSON object
	ID   string
}

// MarshalJSON writes the call as JMAP's three-element array.
func (i Invocation) MarshalJSON() ([]byte, error) {
	return json.Marshal([]any{i.Name, i.Args, i.ID})
}

// ResultReference points at a value in the answer to an earlier call of
// the same request (RFC 8620 3.7); it goes into an argument named
// "#<name>", e.g. "#ids".
type ResultReference struct {
	ResultOf string `json:"resultOf"`
	Name     string `json:"name"`
	Path     string `json:"path"`
}

// Ref makes a ResultReference.
func Ref(callID, method, path string) ResultReference {
	return ResultReference{ResultOf: callID, Name: method, Path: path}
}

// MethodResponse is one answer: [name, arguments, call id].
type MethodResponse struct {
	Name string
	Args json.RawMessage
	ID   string

	err *MethodError // the cleaned error of an "error" answer
}

// UnmarshalJSON reads the three-element array.
func (m *MethodResponse) UnmarshalJSON(b []byte) error {
	var parts []json.RawMessage
	if err := json.Unmarshal(b, &parts); err != nil || len(parts) != 3 {
		return errors.New("a method answer is not valid")
	}
	if err := json.Unmarshal(parts[0], &m.Name); err != nil {
		return errors.New("a method answer is not valid")
	}
	if err := json.Unmarshal(parts[2], &m.ID); err != nil {
		return errors.New("a method answer is not valid")
	}
	if len(parts[1]) == 0 || parts[1][0] != '{' {
		return errors.New("a method answer is not valid")
	}
	m.Args = parts[1]
	return nil
}

// Err is the method-level error of an "error" answer (nil otherwise).
func (m *MethodResponse) Err() error {
	if m.err != nil {
		return m.err
	}
	return nil
}

// Decode reads the arguments into v, or returns the *MethodError of an
// "error" answer.
func (m *MethodResponse) Decode(v any) error {
	if m.err != nil {
		return m.err
	}
	if err := json.Unmarshal(m.Args, v); err != nil {
		return remote.Fail(remote.CodeProtocol, "the server's answer to "+m.Name+" is not valid")
	}
	return nil
}

// Responses are the answers of a request in order.
type Responses []MethodResponse

// Get returns the first answer to the call with id whose name is not
// that of an implicit call (e.g. the Email/set that EmailSubmission/set
// with onSuccessUpdateEmail adds): an "error" answer or one named method.
func (r Responses) Get(id, method string) (*MethodResponse, error) {
	for i := range r {
		if r[i].ID == id && (r[i].Name == method || r[i].Name == "error") {
			return &r[i], nil
		}
	}
	return nil, remote.Fail(remote.CodeProtocol, "the server did not answer "+method)
}

// Do sends calls with the capabilities in using (core is added). The
// calls are split into several HTTP requests when there are more than
// the server's maxCallsInRequest, keeping calls that refer to each other
// (back-references "#…") in one request, and passing created ids on
// (createdIds). A call id must be unique within calls.
func (c *Client) Do(ctx context.Context, using []string, calls ...Invocation) (Responses, error) {
	if len(calls) == 0 {
		return nil, nil
	}
	s, err := c.currentSession(ctx)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(using, CapCore) {
		using = append([]string{CapCore}, using...)
	}
	for _, u := range using {
		if !s.Has(u) {
			return nil, &RequestError{Type: ErrUnknownCapability, Detail: "the server does not offer " + remote.Clean(u)}
		}
	}
	ids := make(map[string]int, len(calls))
	minRef := make([]int, len(calls))
	for i, call := range calls {
		if call.ID == "" || call.Name == "" {
			return nil, errors.New("jmap: a call needs a name and an id")
		}
		if _, dup := ids[call.ID]; dup {
			return nil, fmt.Errorf("jmap: call id %q used twice", call.ID)
		}
		ids[call.ID] = i
		minRef[i] = i
		refs, err := backRefs(call.Args)
		if err != nil {
			return nil, err
		}
		for _, r := range refs {
			j, ok := ids[r]
			if !ok {
				return nil, fmt.Errorf("jmap: call %q refers to the unknown call %q", call.ID, r)
			}
			minRef[i] = min(minRef[i], minRef[j])
		}
	}
	chunks, err := chunkCalls(minRef, s.Core.MaxCallsInRequest)
	if err != nil {
		return nil, err
	}
	var out Responses
	created := map[string]string{}
	for _, ch := range chunks {
		part := calls[ch[0]:ch[1]]
		resp, err := c.post(ctx, s, using, part, created)
		if err != nil {
			return nil, err
		}
		out = append(out, resp...)
	}
	return out, nil
}

// chunkCalls splits [0, n) into ranges of at most limit calls such that
// no call refers (transitively) to a call in an earlier range.
func chunkCalls(minRef []int, limit int) ([][2]int, error) {
	n := len(minRef)
	suffixMin := make([]int, n+1)
	suffixMin[n] = n
	for i := n - 1; i >= 0; i-- {
		suffixMin[i] = min(minRef[i], suffixMin[i+1])
	}
	var out [][2]int
	for start := 0; start < n; {
		end := min(start+limit, n)
		for end > start && end < n && suffixMin[end] < end {
			end--
		}
		if end == start {
			return nil, &RequestError{Type: ErrLimit, Limit: "maxCallsInRequest",
				Detail: "calls that refer to each other are more than the server takes in one request"}
		}
		out = append(out, [2]int{start, end})
		start = end
	}
	return out, nil
}

// backRefs lists the call ids that the top-level "#…" arguments of args
// refer to.
func backRefs(args any) ([]string, error) {
	b, err := json.Marshal(args)
	if err != nil {
		return nil, fmt.Errorf("jmap: arguments: %w", err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, errors.New("jmap: the arguments of a call must be an object")
	}
	var out []string
	for k, v := range m {
		if !strings.HasPrefix(k, "#") {
			continue
		}
		var r ResultReference
		if err := json.Unmarshal(v, &r); err != nil || r.ResultOf == "" {
			return nil, fmt.Errorf("jmap: argument %q is not a result reference", k)
		}
		out = append(out, r.ResultOf)
	}
	return out, nil
}

// currentSession returns the session, read again first when the server
// said its state changed.
func (c *Client) currentSession(ctx context.Context) (*Session, error) {
	c.mu.Lock()
	s, stale := c.session, c.stale
	c.mu.Unlock()
	if s == nil {
		return nil, errors.New("jmap: not connected")
	}
	if stale {
		if err := c.Refresh(ctx); err != nil {
			return nil, err
		}
		c.mu.Lock()
		s = c.session
		c.mu.Unlock()
	}
	return s, nil
}

// post sends one API request and reads its answer. created carries
// creation ids from earlier requests and receives the new ones.
func (c *Client) post(ctx context.Context, s *Session, using []string, calls []Invocation, created map[string]string) (Responses, error) {
	req := struct {
		Using       []string          `json:"using"`
		MethodCalls []Invocation      `json:"methodCalls"`
		CreatedIDs  map[string]string `json:"createdIds,omitempty"`
	}{using, calls, created}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("jmap: request: %w", err)
	}
	limit := MaxRequestBytes
	if s.Core.MaxSizeRequest > 0 {
		limit = min(limit, s.Core.MaxSizeRequest)
	}
	if int64(len(body)) > limit {
		return nil, &RequestError{Type: ErrLimit, Limit: "maxSizeRequest", Detail: "the request is larger than the server takes"}
	}
	u, err := url.Parse(s.APIURL)
	if err != nil {
		return nil, remote.Fail(remote.CodeProtocol, "the server's JMAP addresses are not valid")
	}
	resp, err := c.send(ctx, http.MethodPost, u, "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, c.httpError(resp)
	}
	defer resp.Body.Close()
	var answer struct {
		MethodResponses Responses         `json:"methodResponses"`
		CreatedIDs      map[string]string `json:"createdIds"`
		SessionState    string            `json:"sessionState"`
	}
	if err := readJSON(resp.Body, MaxResponseBytes, &answer); err != nil {
		return nil, c.fail(err)
	}
	if answer.MethodResponses == nil {
		return nil, remote.Fail(remote.CodeProtocol, "the server's answer is not a JMAP response")
	}
	sent := make(map[string]bool, len(calls))
	for _, call := range calls {
		sent[call.ID] = true
	}
	for i := range answer.MethodResponses {
		m := &answer.MethodResponses[i]
		if !sent[m.ID] {
			return nil, remote.Fail(remote.CodeProtocol, "the server answered a call that was not made")
		}
		if m.Name == "error" {
			var e struct {
				Type        string `json:"type"`
				Description string `json:"description"`
			}
			_ = json.Unmarshal(m.Args, &e)
			method := ""
			for _, call := range calls {
				if call.ID == m.ID {
					method = call.Name
					break
				}
			}
			m.err = &MethodError{Method: method, Type: remote.Clean(e.Type), Description: remote.Clean(e.Description, c.creds.secrets()...)}
		}
	}
	for k, v := range answer.CreatedIDs {
		created[k] = v
	}
	if answer.SessionState != "" && answer.SessionState != s.State {
		c.mu.Lock()
		if c.session == s {
			c.stale = true
		}
		c.mu.Unlock()
	}
	return answer.MethodResponses, nil
}

// call makes one method call and decodes its answer into v.
func (c *Client) call(ctx context.Context, using []string, method string, args, v any) error {
	resp, err := c.Do(ctx, using, Invocation{Name: method, Args: args, ID: "0"})
	if err != nil {
		return err
	}
	m, err := resp.Get("0", method)
	if err != nil {
		return err
	}
	return m.Decode(v)
}
