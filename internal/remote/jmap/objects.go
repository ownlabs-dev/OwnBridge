package jmap

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

// UTCDate is a time written as JMAP's UTCDate ("2026-12-09T10:00:00Z").
type UTCDate time.Time

// MarshalJSON writes the time in UTC to the second.
func (d UTCDate) MarshalJSON() ([]byte, error) {
	return json.Marshal(time.Time(d).UTC().Truncate(time.Second).Format(time.RFC3339))
}

// UnmarshalJSON reads an RFC 3339 time.
func (d *UTCDate) UnmarshalJSON(b []byte) error {
	var t time.Time
	if err := t.UnmarshalJSON(b); err != nil {
		return err
	}
	*d = UTCDate(t)
	return nil
}

// Time returns the time.
func (d UTCDate) Time() time.Time { return time.Time(d) }

// getResult is the answer of a /get.
type getResult struct {
	State    string            `json:"state"`
	List     []json.RawMessage `json:"list"`
	NotFound []string          `json:"notFound"`
}

// getObjects calls method (Foo/get) for ids, split by the server's
// maxObjectsInGet; ids nil asks for all. extra are further arguments.
func getObjects[T any](ctx context.Context, c *Client, using []string, method, accountID string, ids []string, properties []string, extra map[string]any) (list []T, notFound []string, state string, err error) {
	s, err := c.currentSession(ctx)
	if err != nil {
		return nil, nil, "", err
	}
	args := func(part []string) map[string]any {
		a := map[string]any{"accountId": accountID, "ids": part}
		if properties != nil {
			a["properties"] = properties
		}
		maps.Copy(a, extra)
		return a
	}
	var calls []Invocation
	if ids == nil {
		calls = append(calls, Invocation{Name: method, Args: args(nil), ID: "g0"})
	} else {
		if len(ids) == 0 {
			return nil, nil, "", nil
		}
		for i, part := range chunk(ids, s.Core.MaxObjectsInGet) {
			calls = append(calls, Invocation{Name: method, Args: args(part), ID: "g" + strconv.Itoa(i)})
		}
	}
	resp, err := c.Do(ctx, using, calls...)
	if err != nil {
		return nil, nil, "", err
	}
	for _, call := range calls {
		m, err := resp.Get(call.ID, method)
		if err != nil {
			return nil, nil, "", err
		}
		var r getResult
		if err := m.Decode(&r); err != nil {
			return nil, nil, "", err
		}
		for _, raw := range r.List {
			var v T
			if err := json.Unmarshal(raw, &v); err != nil {
				return nil, nil, "", remote.Fail(remote.CodeProtocol, "the server's answer to "+method+" is not valid")
			}
			list = append(list, v)
		}
		notFound = append(notFound, r.NotFound...)
		state = r.State
	}
	return list, notFound, state, nil
}

func chunk[T any](s []T, n int) [][]T {
	if n < 1 {
		n = 1
	}
	var out [][]T
	for len(s) > n {
		out = append(out, s[:n:n])
		s = s[n:]
	}
	return append(out, s)
}

// SetResult is the answer of one or more /set calls.
type SetResult struct {
	NewState     string
	Created      map[string]json.RawMessage // creation id → properties the server set (with "id")
	Updated      []string
	Destroyed    []string
	NotCreated   map[string]*SetError
	NotUpdated   map[string]*SetError
	NotDestroyed map[string]*SetError
}

// CreatedID is the id the server gave the object created as cid ("" when
// it was not created).
func (r *SetResult) CreatedID(cid string) string {
	var v struct {
		ID string `json:"id"`
	}
	if raw, ok := r.Created[cid]; ok && json.Unmarshal(raw, &v) == nil {
		return v.ID
	}
	return ""
}

// Err returns the first failure (by creation id or id), nil when every
// object succeeded.
func (r *SetResult) Err() error {
	for _, m := range []map[string]*SetError{r.NotCreated, r.NotUpdated, r.NotDestroyed} {
		if len(m) > 0 {
			k := slices.Sorted(maps.Keys(m))[0]
			return m[k]
		}
	}
	return nil
}

type setAnswer struct {
	NewState     string                     `json:"newState"`
	Created      map[string]json.RawMessage `json:"created"`
	Updated      map[string]json.RawMessage `json:"updated"`
	Destroyed    []string                   `json:"destroyed"`
	NotCreated   map[string]*SetError       `json:"notCreated"`
	NotUpdated   map[string]*SetError       `json:"notUpdated"`
	NotDestroyed map[string]*SetError       `json:"notDestroyed"`
}

func (r *SetResult) add(a setAnswer, secrets []string) {
	if a.NewState != "" {
		r.NewState = a.NewState
	}
	if r.Created == nil {
		r.Created = map[string]json.RawMessage{}
		r.NotCreated = map[string]*SetError{}
		r.NotUpdated = map[string]*SetError{}
		r.NotDestroyed = map[string]*SetError{}
	}
	maps.Copy(r.Created, a.Created)
	r.Updated = append(r.Updated, slices.Sorted(maps.Keys(a.Updated))...)
	r.Destroyed = append(r.Destroyed, a.Destroyed...)
	for dst, src := range map[*map[string]*SetError]map[string]*SetError{&r.NotCreated: a.NotCreated, &r.NotUpdated: a.NotUpdated, &r.NotDestroyed: a.NotDestroyed} {
		for k, e := range src {
			if e == nil {
				e = &SetError{Type: "unknown"}
			}
			e.clean(secrets)
			(*dst)[k] = e
		}
	}
}

// setArgs are the objects of a /set.
type setArgs struct {
	Create  map[string]any
	Update  map[string]map[string]any // id → patch
	Destroy []string
	Extra   map[string]any // further arguments, sent with every part
}

// setObjects calls method (Foo/set), split by the server's
// maxObjectsInSet.
func (c *Client) setObjects(ctx context.Context, using []string, method, accountID string, a setArgs) (*SetResult, error) {
	s, err := c.currentSession(ctx)
	if err != nil {
		return nil, err
	}
	type item struct {
		kind int // 0 create, 1 update, 2 destroy
		id   string
	}
	var items []item
	for _, k := range slices.Sorted(maps.Keys(a.Create)) {
		items = append(items, item{0, k})
	}
	for _, k := range slices.Sorted(maps.Keys(a.Update)) {
		items = append(items, item{1, k})
	}
	for _, k := range a.Destroy {
		items = append(items, item{2, k})
	}
	if len(items) == 0 {
		return &SetResult{}, nil
	}
	var calls []Invocation
	for i, part := range chunk(items, s.Core.MaxObjectsInSet) {
		args := map[string]any{"accountId": accountID}
		maps.Copy(args, a.Extra)
		create, update, destroy := map[string]any{}, map[string]any{}, []string{}
		for _, it := range part {
			switch it.kind {
			case 0:
				create[it.id] = a.Create[it.id]
			case 1:
				update[it.id] = a.Update[it.id]
			case 2:
				destroy = append(destroy, it.id)
			}
		}
		if len(create) > 0 {
			args["create"] = create
		}
		if len(update) > 0 {
			args["update"] = update
		}
		if len(destroy) > 0 {
			args["destroy"] = destroy
		}
		calls = append(calls, Invocation{Name: method, Args: args, ID: "s" + strconv.Itoa(i)})
	}
	resp, err := c.Do(ctx, using, calls...)
	if err != nil {
		return nil, err
	}
	res := &SetResult{}
	for _, call := range calls {
		m, err := resp.Get(call.ID, method)
		if err != nil {
			return nil, err
		}
		var ans setAnswer
		if err := m.Decode(&ans); err != nil {
			return nil, err
		}
		res.add(ans, c.creds.secrets())
	}
	return res, nil
}

// one returns the failure of the single object of a /set.
func one(r *SetResult, err error) error {
	if err != nil {
		return err
	}
	return r.Err()
}

// pointer escapes a JSON pointer segment (RFC 6901) for a patch path.
func pointer(s string) string {
	return strings.NewReplacer("~", "~0", "/", "~1").Replace(s)
}
