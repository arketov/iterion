package binding

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/arketov/iterion/pkg/internal/mongoutil"
)

// CollectionName is the cloud collection holding the bindings; `_id` is the
// binding key (the team), the way `forge_board_bindings` keys its records.
const CollectionName = "weeek_board_bindings"

// DueIndexName is the one index besides `_id`: (enabled, last_synced_at),
// which serves the due scan the worker makes on every tick across every team.
const DueIndexName = "weeek_binding_due"

// maxCASAttempts bounds the retries of a conditional update that lost to a
// concurrent write. Every lost attempt means another operation made progress,
// so the bound is a guard against a defect, not a policy.
const maxCASAttempts = 200

// MongoStore is the cloud binding store. The document is flat except for the
// lists of the settings (arrays of sub-documents in the operator's order) and
// the nested groups `last_pass`, `last_error`, `unconfirmed` and `degraded`;
// times are BSON dates (milliseconds), identifiers int64.
//
// Every operation writes only the fields it owns, with `$set` and `$unset`
// by `_id`: a document is never replaced whole, so a field a later build
// wrote and this one does not know is never erased. Every operation except
// the create and the delete is a conditional update: it reads the document,
// decides by the shared rules (rules.go) and writes with a filter that pins
// the fields the decision read to the values it saw. When the filter misses —
// another replica or an operator wrote in between — the operation starts over
// from a fresh read, so the outcome is the one a serial order of the
// operations would give: a claim of two replicas on one watermark has one
// winner, a release by a stale owner is refused, and an edit of the settings
// and the write of a result do not lose one another.
type MongoStore struct {
	coll *mongo.Collection
	now  func() time.Time
}

var _ Store = (*MongoStore)(nil)

// NewMongoStore returns the store over db's CollectionName collection.
func NewMongoStore(db *mongo.Database, opts ...Option) *MongoStore {
	o := buildOptions(opts)
	return &MongoStore{coll: db.Collection(CollectionName), now: o.now}
}

// EnsureSchema creates the index. It is idempotent: a second call on an
// existing collection is harmless and an index conflict under the same name
// is absorbed. Uniqueness needs no index of its own: the key is `_id`.
func (s *MongoStore) EnsureSchema(ctx context.Context) error {
	_, err := s.coll.Indexes().CreateMany(ctx, []mongo.IndexModel{{
		Keys:    bson.D{{Key: fEnabled, Value: 1}, {Key: fLastSyncedAt, Value: 1}},
		Options: options.Index().SetName(DueIndexName),
	}})
	if err != nil && !mongoutil.IsIndexConflict(err) {
		return fmt.Errorf("binding: ensure %s indexes: %w", CollectionName, err)
	}
	return nil
}

// allFields lists the fields of a record in the order a new document gets
// them; `_id` first.
var allFields = []string{
	fProjectID, fProjectName, fBoardID, fBoardName, fMapping, fEntryState,
	fImportRules, fAssigneeFilter, fAssigneeMembers, fMemberNames, fStatusMap, fTagMap,
	fMarkCompletedOnDone, fCloseOnCompleted, fCommentsFromWeeek, fCommentsToWeeek, fCommentPrefix,
	fCommentsFromWeeekSince, fCommentsToWeeekSince, fIntervalSeconds,
	fEnabled, fSuspendedReason, fSuspendedAt, fLastSyncedAt, fSyncLeaseUntil, fSyncLeaseOwner,
	fRetryNotBefore, fFailureStreak, fLastPass, fLastError, fUnconfirmed, fDegraded, fCreatedAt, fUpdatedAt,
}

// mongoValue returns the value a field is stored with and whether it is
// stored at all: an optional field with an empty value is not written (and an
// update unsets it). The five logical settings are always stored.
func mongoValue(b *Binding, name string) (any, bool) {
	switch name {
	case fProjectID:
		return b.ProjectID, true
	case fProjectName:
		return b.ProjectName, b.ProjectName != ""
	case fBoardID:
		return b.BoardID, b.BoardID != 0
	case fBoardName:
		return b.BoardName, b.BoardName != ""
	case fMapping:
		return b.Mapping, len(b.Mapping) > 0
	case fEntryState:
		return b.EntryState, b.EntryState != ""
	case fImportRules:
		return b.ImportRules, len(b.ImportRules) > 0
	case fAssigneeFilter:
		return b.AssigneeFilter, true
	case fAssigneeMembers:
		return b.AssigneeMembers, len(b.AssigneeMembers) > 0
	case fMemberNames:
		return b.MemberNames, len(b.MemberNames) > 0
	case fStatusMap:
		return b.StatusMap, len(b.StatusMap) > 0
	case fTagMap:
		return b.TagMap, len(b.TagMap) > 0
	case fMarkCompletedOnDone:
		return b.MarkCompletedOnDone, true
	case fCloseOnCompleted:
		return b.CloseOnCompleted, true
	case fCommentsFromWeeek:
		return b.CommentsFromWeeek, true
	case fCommentsToWeeek:
		return b.CommentsToWeeek, true
	case fCommentPrefix:
		return b.CommentPrefix, b.CommentPrefix != ""
	case fCommentsFromWeeekSince:
		return b.CommentsFromWeeekSince, !b.CommentsFromWeeekSince.IsZero()
	case fCommentsToWeeekSince:
		return b.CommentsToWeeekSince, !b.CommentsToWeeekSince.IsZero()
	case fIntervalSeconds:
		return b.IntervalSeconds, true
	case fEnabled:
		return b.Enabled, true
	case fSuspendedReason:
		return string(b.SuspendedReason), b.SuspendedReason != ""
	case fSuspendedAt:
		return b.SuspendedAt, !b.SuspendedAt.IsZero()
	case fLastSyncedAt:
		return b.LastSyncedAt, !b.LastSyncedAt.IsZero()
	case fSyncLeaseUntil:
		return b.SyncLeaseUntil, !b.SyncLeaseUntil.IsZero()
	case fSyncLeaseOwner:
		return b.SyncLeaseOwner, b.SyncLeaseOwner != ""
	case fRetryNotBefore:
		return b.RetryNotBefore, !b.RetryNotBefore.IsZero()
	case fFailureStreak:
		return b.FailureStreak, true
	case fLastPass:
		return b.LastPass, b.LastPass != nil
	case fLastError:
		return b.LastError, b.LastError != nil
	case fUnconfirmed:
		return b.Unconfirmed, b.Unconfirmed != nil
	case fDegraded:
		return b.Degraded, !b.Degraded.Empty()
	case fCreatedAt:
		return b.CreatedAt, true
	case fUpdatedAt:
		return b.UpdatedAt, true
	}
	panic("binding: unknown field " + name)
}

func decode(raw bson.Raw) (Binding, error) {
	var b Binding
	if err := bson.Unmarshal(raw, &b); err != nil {
		return Binding{}, fmt.Errorf("binding: decode the document: %w", err)
	}
	b.normalize()
	return b, nil
}

func (s *MongoStore) Create(ctx context.Context, key string, settings Settings) (Binding, error) {
	b, err := newBinding(key, settings, s.now())
	if err != nil {
		return Binding{}, err
	}
	doc := bson.D{{Key: "_id", Value: key}}
	for _, name := range allFields {
		if v, ok := mongoValue(&b, name); ok {
			doc = append(doc, bson.E{Key: name, Value: v})
		}
	}
	if _, err := s.coll.InsertOne(ctx, doc); err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return Binding{}, ErrExists
		}
		return Binding{}, fmt.Errorf("binding: create: %w", err)
	}
	return b.Clone(), nil
}

// cas is the conditional update every changing operation but the create and
// the delete goes through. reads names the stored fields fn's decision looks
// at: they are pinned in the filter to the values the read saw (an absent
// field is pinned as absent). fn changes the copy it is given and returns the
// names of the fields it wrote; none means nothing to store — the answer is
// then the one of the read itself.
func (s *MongoStore) cas(ctx context.Context, key string, reads []string, fn func(b *Binding) (touched []string, err error)) (Binding, error) {
	for attempt := 0; attempt < maxCASAttempts; attempt++ {
		raw, err := s.coll.FindOne(ctx, bson.D{{Key: "_id", Value: key}}).Raw()
		if err != nil {
			if errors.Is(err, mongo.ErrNoDocuments) {
				return Binding{}, ErrNotFound
			}
			return Binding{}, fmt.Errorf("binding: read: %w", err)
		}
		b, err := decode(raw)
		if err != nil {
			return Binding{}, err
		}
		touched, err := fn(&b)
		if err != nil {
			return Binding{}, err
		}
		if len(touched) == 0 {
			return b.Clone(), nil
		}
		filter := bson.D{{Key: "_id", Value: key}}
		for _, name := range reads {
			if v, err := raw.LookupErr(name); err == nil {
				filter = append(filter, bson.E{Key: name, Value: v})
			} else {
				filter = append(filter, bson.E{Key: name, Value: bson.D{{Key: "$exists", Value: false}}})
			}
		}
		set, unset := bson.D{}, bson.D{}
		seen := make(map[string]bool, len(touched))
		for _, name := range touched {
			if seen[name] {
				continue
			}
			seen[name] = true
			if v, ok := mongoValue(&b, name); ok {
				set = append(set, bson.E{Key: name, Value: v})
			} else {
				unset = append(unset, bson.E{Key: name, Value: ""})
			}
		}
		update := bson.D{}
		if len(set) > 0 {
			update = append(update, bson.E{Key: "$set", Value: set})
		}
		if len(unset) > 0 {
			update = append(update, bson.E{Key: "$unset", Value: unset})
		}
		res, err := s.coll.UpdateOne(ctx, filter, update)
		if err != nil {
			return Binding{}, fmt.Errorf("binding: update: %w", err)
		}
		if res.MatchedCount == 1 {
			return b.Clone(), nil
		}
		if err := ctx.Err(); err != nil {
			return Binding{}, err
		}
	}
	return Binding{}, fmt.Errorf("binding: update of %q lost to concurrent writes %d times", key, maxCASAttempts)
}

func (s *MongoStore) UpdateSettings(ctx context.Context, key string, settings Settings) (Binding, error) {
	// The decision reads the address (a change erases the history), the
	// degradation (it is pruned against the new lists and entry state) and the
	// two comment flags with their moments (a flag that goes on is stamped, one
	// that stays on keeps its moment).
	return s.cas(ctx, key, []string{fProjectID, fBoardID, fEntryState, fDegraded,
		fCommentsFromWeeek, fCommentsToWeeek, fCommentsFromWeeekSince, fCommentsToWeeekSince},
		func(b *Binding) ([]string, error) { return b.applySettings(settings, s.now()) })
}

func (s *MongoStore) Enable(ctx context.Context, key string) (Binding, error) {
	return s.cas(ctx, key, []string{fEnabled, fSuspendedReason},
		func(b *Binding) ([]string, error) { return b.enable(s.now()), nil })
}

func (s *MongoStore) Disable(ctx context.Context, key string) (Binding, error) {
	return s.cas(ctx, key, []string{fEnabled},
		func(b *Binding) ([]string, error) { return b.disable(s.now()), nil })
}

func (s *MongoStore) ClearSuspension(ctx context.Context, key string, reason SuspendedReason) (Binding, bool, error) {
	if err := checkReason(reason); err != nil {
		return Binding{}, false, err
	}
	applied := false
	b, err := s.cas(ctx, key, []string{fEnabled, fSuspendedReason}, func(b *Binding) ([]string, error) {
		touched := b.clearSuspension(reason, s.now())
		applied = len(touched) > 0
		return touched, nil
	})
	return b, applied, err
}

func (s *MongoStore) Get(ctx context.Context, key string) (Binding, error) {
	raw, err := s.coll.FindOne(ctx, bson.D{{Key: "_id", Value: key}}).Raw()
	if err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return Binding{}, ErrNotFound
		}
		return Binding{}, fmt.Errorf("binding: read: %w", err)
	}
	return decode(raw)
}

func (s *MongoStore) find(ctx context.Context, filter bson.D) ([]Binding, error) {
	cur, err := s.coll.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: fCreatedAt, Value: 1}, {Key: "_id", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("binding: list: %w", err)
	}
	defer cur.Close(ctx)
	var out []Binding
	for cur.Next(ctx) {
		b, err := decode(cur.Current)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	if err := cur.Err(); err != nil {
		return nil, fmt.Errorf("binding: list: %w", err)
	}
	return out, nil
}

func (s *MongoStore) List(ctx context.Context) ([]Binding, error) {
	return s.find(ctx, bson.D{})
}

// Due filters server-side on what the index serves (enabled, not suspended)
// and finishes the arithmetic in Go: Mongo cannot compare the watermark with
// `now − <interval of the document>` without an aggregation, and there is one
// document per team.
func (s *MongoStore) Due(ctx context.Context, now time.Time) ([]Binding, error) {
	all, err := s.find(ctx, bson.D{
		{Key: fEnabled, Value: true},
		{Key: fSuspendedReason, Value: bson.D{{Key: "$exists", Value: false}}},
	})
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, b := range all {
		if b.Due(now) {
			out = append(out, b)
		}
	}
	sortByDue(out)
	return out, nil
}

func (s *MongoStore) Claim(ctx context.Context, key string, seen, at time.Time, owner string, lease time.Duration) (Binding, bool, error) {
	if err := checkOwner(owner); err != nil {
		return Binding{}, false, err
	}
	seen, at = Norm(seen), Norm(at)
	claimed := false
	b, err := s.cas(ctx, key,
		[]string{fEnabled, fSuspendedReason, fRetryNotBefore, fLastSyncedAt, fSyncLeaseUntil, fSyncLeaseOwner},
		func(b *Binding) ([]string, error) {
			touched, won := b.claim(seen, at, owner, lease)
			claimed = won
			return touched, nil
		})
	if err != nil || !claimed {
		return Binding{}, false, err
	}
	return b, true, nil
}

func (s *MongoStore) Suspend(ctx context.Context, key string, pass PassRef, reason SuspendedReason, at time.Time) (bool, error) {
	if err := checkReason(reason); err != nil {
		return false, err
	}
	applied := false
	_, err := s.cas(ctx, key, []string{fSyncLeaseOwner, fProjectID, fBoardID, fEnabled, fSuspendedReason},
		func(b *Binding) ([]string, error) {
			if err := b.checkPass(pass); err != nil {
				return nil, err
			}
			touched, ok, err := b.suspend(reason, at)
			applied = ok
			return touched, err
		})
	return applied, err
}

func (s *MongoStore) RecordResult(ctx context.Context, key string, pass PassRef, r Result) error {
	_, err := s.cas(ctx, key, []string{fSyncLeaseOwner, fProjectID, fBoardID, fMapping, fTagMap, fFailureStreak},
		func(b *Binding) ([]string, error) {
			if err := b.checkPass(pass); err != nil {
				return nil, err
			}
			return b.applyResult(r)
		})
	return err
}

func (s *MongoStore) Release(ctx context.Context, key, owner string) error {
	_, err := s.cas(ctx, key, []string{fSyncLeaseOwner},
		func(b *Binding) ([]string, error) { return b.release(owner) })
	return err
}

func (s *MongoStore) Delete(ctx context.Context, key string) error {
	res, err := s.coll.DeleteOne(ctx, bson.D{{Key: "_id", Value: key}})
	if err != nil {
		return fmt.Errorf("binding: delete: %w", err)
	}
	if res.DeletedCount == 0 {
		return ErrNotFound
	}
	return nil
}
