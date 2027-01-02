package audit

import (
	"context"
	"errors"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/lookup"
)

// errNotRecorded means the organization of a change was not there to hang its row on.
var errNotRecorded = errors.New("no row written")

// actorLabel is how the actor is named now: the email of a user, the name of a service key; "" when the row is gone.
func actorLabel(ctx context.Context, tx db.TenantTx, a Actor) (string, error) {
	q := New(db.Q(tx))
	var label string
	var err error
	switch a.kind {
	case actorUser:
		label, err = q.ActorEmail(ctx, a.id)
	case actorServiceKey:
		label, err = q.ActorKeyName(ctx, a.id)
	case actorSystem:
		return string(actorSystem), nil
	}
	label, _, err = lookup.Found(label, err, "read audit actor")
	return label, err
}

func addEvent(ctx context.Context, tx db.TenantTx, p InsertEventParams) error {
	n, err := New(db.Q(tx)).InsertEvent(ctx, p)
	if err == nil && n == 0 {
		err = errNotRecorded
	}
	return db.Wrap(err, "insert audit event")
}

// readNextTenant is the next organization with a trail after after, "" for none.
func readNextTenant(ctx context.Context, tx db.Unscoped, after string) (string, error) {
	id, err := New(db.Q(tx)).NextTenant(ctx, after)
	return id, db.Wrap(err, "next audit organization")
}

func deleteEvents(ctx context.Context, tx db.Unscoped, p PurgeEventsParams) (int64, error) {
	n, err := New(db.Q(tx)).PurgeEvents(ctx, p)
	return n, db.Wrap(err, "purge audit events")
}
