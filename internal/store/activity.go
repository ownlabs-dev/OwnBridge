package store

// From ownmail internal/store/activity.go and settings.go (main), adapted:
// entries belong to a user.

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/ownlabs-dev/ablage"
)

// Activity is one entry of the activity log. Never secrets, never mail
// content.
type Activity struct {
	ID     string
	At     time.Time
	UserID string
	Actor  string
	Action string
	Target string
	Detail string
}

// AddActivity appends an entry; At is set to now.
func (s *Store) AddActivity(ctx context.Context, a Activity) error {
	return s.tx(ctx, func(r repos) error {
		// The next number; transactions are serialized (see Open), so no
		// one else takes it in between.
		res, err := r.activity.Aggregate(ctx, ablage.Aggregation{Values: []ablage.Agg{ablage.Max("seq", "last")}})
		if err != nil {
			return err
		}
		var last int64
		if len(res) > 0 {
			last, _ = res[0]["last"].(int64)
		}
		return r.activity.Create(ctx, &activityRow{Seq: last + 1, At: s.now(), UserID: a.UserID, Actor: a.Actor,
			Action: a.Action, Target: a.Target, Detail: a.Detail})
	})
}

// Activities returns a user's newest entries first.
func (s *Store) Activities(ctx context.Context, userID string, limit int) ([]Activity, error) {
	list, err := s.r.activity.Find(ctx, ablage.Query{
		Where:   ablage.Eq("user_id", userID),
		OrderBy: []ablage.Order{ablage.Desc("seq")},
		Limit:   max(limit, 0),
	})
	if err != nil {
		return nil, err
	}
	out := make([]Activity, len(list))
	for i, a := range list {
		out[i] = Activity{ID: a.ID, At: a.At, UserID: a.UserID, Actor: a.Actor, Action: a.Action, Target: a.Target, Detail: a.Detail}
	}
	return out, nil
}

// Settings returns every stored setting by key.
func (s *Store) Settings(ctx context.Context) (map[string]string, error) {
	list, err := s.r.settings.Find(ctx, ablage.Query{})
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, v := range list {
		out[v.ID] = v.Value
	}
	return out, nil
}

// PutSettings stores several settings at once, atomically. An empty value
// removes the key.
func (s *Store) PutSettings(ctx context.Context, values map[string]string) error {
	return s.tx(ctx, func(r repos) error {
		for _, k := range slices.Sorted(maps.Keys(values)) {
			var err error
			if v := values[k]; v == "" {
				_, err = r.settings.DeleteWhere(ctx, ablage.Eq("id", k))
			} else {
				err = r.settings.Upsert(ctx, &settingRow{ID: k, Value: v})
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}
