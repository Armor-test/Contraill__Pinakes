package store

import (
	"context"
	"log/slog"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// AuditEvent records security-relevant actions; kept 180 days (TTL index).
type AuditEvent struct {
	ID     bson.ObjectID `bson:"_id" json:"id"`
	At     time.Time     `bson:"at" json:"at"`
	Actor  string        `bson:"actor" json:"actor"` // username, or "public"
	Action string        `bson:"action" json:"action"`
	Target string        `bson:"target" json:"target"`
	IP     string        `bson:"ip" json:"ip"`
	Detail string        `bson:"detail,omitempty" json:"detail,omitempty"`
}

// Audit stores an event; failures are logged, never surfaced to the caller.
func (s *Store) Audit(ctx context.Context, e AuditEvent) {
	e.ID, e.At = bson.NewObjectID(), time.Now().UTC()
	if _, err := s.DB.Collection("audit").InsertOne(context.WithoutCancel(ctx), e); err != nil {
		slog.ErrorContext(ctx, "audit write failed", "action", e.Action, "error", err)
	}
}

func (s *Store) AuditLog(ctx context.Context, limit int64) ([]AuditEvent, error) {
	cur, err := s.DB.Collection("audit").Find(ctx, bson.M{}, options.Find().SetSort(bson.M{"at": -1}).SetLimit(limit))
	if err != nil {
		return nil, err
	}
	out := []AuditEvent{}
	return out, cur.All(ctx, &out)
}
