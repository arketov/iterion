// Package token owns the WEEEK token of a binding key: one ordinary sealed
// team secret, written, opened on request, replaced and deleted, with the
// outgoing-address lock and the masking of the known value.
//
// The token is a secret of the team in the existing sealed generic-secret
// store (cloud: the team's generic_secrets collection in Mongo; local: the
// project secrets file) — no new store, collection or file. The record is
// named `weeek:token`, its id is `weeek-token:<binding key>` (the team id in
// the cloud, `local` locally), so two concurrent first saves for one key make
// one record. The binding record holds neither the token nor a reference to
// it: no record means "no token".
//
// Package token is a leaf of pkg/weeek: it depends only on the sealed secret
// store through the narrow Store interface (and on pkg/secrets for the record
// type and the sealing rule). The WEEEK client receives the token through the
// narrow Opener interface, per request.
//
// What the package guarantees (token spec, "Правила защиты"): the value
// reaches the store only as a sealed blob (З6); no error text, response or
// record field carries it, a tail of it or a fingerprint of it (З1, З2); an
// opened Credential refuses to print (З3); a Redactor masks the known value
// and its encodings (З4); the value leaves only toward a host under the lock
// of its record (З9).
package token

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/arketov/iterion/pkg/secrets"
)

const (
	// SecretName is the name of the token record in the team's secret list.
	// The colon makes it impossible to declare in a workflow `secrets:` block
	// and impossible to create through the generic secret routes and CLI,
	// whose names are [A-Za-z_][A-Za-z0-9_]* (rule З7).
	SecretName = "weeek:token"
	// IDPrefix prefixes the record id: `weeek-token:<binding key>`.
	IDPrefix = "weeek-token:"
	// LocalKey is the binding key of the local mode.
	LocalKey = secrets.LocalScopeTeam
	// formField phrases the form refusal ("WEEEK token contains a space at
	// position 3 …").
	formField = "WEEEK token"
)

// RecordID returns the id of the token record of a binding key.
func RecordID(key string) string { return IDPrefix + key }

// Store is the part of the sealed generic-secret store the package uses.
// secrets.GenericSecretStore (Mongo), the local file store and the memory
// store all satisfy it. The caller's context carries the tenant for the
// Mongo implementation.
type Store interface {
	Get(ctx context.Context, id string) (secrets.GenericSecret, error)
	Create(ctx context.Context, s secrets.GenericSecret) error
	Update(ctx context.Context, s secrets.GenericSecret) error
	Delete(ctx context.Context, id string) error
}

// Opener is the narrow interface the WEEEK client takes: open the token for
// one request. Implementations must not cache the value between calls.
type Opener interface {
	Open(ctx context.Context) (Credential, error)
}

// Manager reads and writes the token record of one binding key.
type Manager struct {
	store    Store
	sealer   secrets.Sealer
	key      string
	now      func() time.Time
	redactor *Redactor
}

var _ Opener = (*Manager)(nil)

// Option tunes a Manager.
type Option func(*Manager)

// WithClock sets the clock that stamps the creation time (tests).
func WithClock(now func() time.Time) Option {
	return func(m *Manager) {
		if now != nil {
			m.now = now
		}
	}
}

// WithRedactor makes the Manager register every value it receives (Save) or
// opens (Open) in r, so the masking pass of the logs knows the current token.
func WithRedactor(r *Redactor) Option {
	return func(m *Manager) { m.redactor = r }
}

// New returns a Manager for the binding key (the team id in the cloud,
// LocalKey locally). sealer may be nil: that is the state "no sealing
// mechanism", and every operation that needs it fails with
// ErrSecretsUnavailable — plaintext is never written.
func New(store Store, sealer secrets.Sealer, key string, opts ...Option) (*Manager, error) {
	if store == nil {
		return nil, errors.New("token: nil secret store")
	}
	if key == "" {
		return nil, errors.New("token: empty binding key")
	}
	m := &Manager{store: store, sealer: sealer, key: key, now: func() time.Time { return time.Now().UTC() }}
	for _, o := range opts {
		o(m)
	}
	return m, nil
}

// ValidateShape applies the token form rule before any network call: one run
// of visible characters, no spaces, line breaks or invisible characters,
// valid UTF-8; spaces at the edges are rejected, not trimmed. The refusal
// names the rule and the position, never the value.
func ValidateShape(value string) error {
	if err := secrets.ValidateTokenShape(formField, value); err != nil {
		return shapeError(err.Error())
	}
	return nil
}

// SaveInput is a token to store.
type SaveInput struct {
	// Value is the token, already accepted by the check against WEEEK.
	Value string
	// APIHost is the host of the API address the token will be sent to: the
	// process-configured override when one is active, else DefaultAPIHost.
	// It becomes the lock of the record (`allowed_hosts`).
	APIHost string
	// CreatedBy is the operator who saved the token (empty locally). It is
	// set when the record is created and not changed by a replacement.
	CreatedBy string
}

// Save writes the token as a sealed record, creating it or replacing the
// value atomically by the record id. The caller has already checked the value
// against WEEEK (check first, then save); Save checks the form again so the
// store can never receive a value of a wrong form.
//
// The record carries no tail, no fingerprint, no last-use time and no
// personal scope. A replacement keeps the creator and the creation time and
// takes the lock of the new save. On any failure the previous value stays.
func (m *Manager) Save(ctx context.Context, in SaveInput) error {
	m.redactor.Add(in.Value)
	if err := ValidateShape(in.Value); err != nil {
		return err
	}
	host := canonicalHost(in.APIHost)
	if host == "" {
		return ErrClientMisconfigured
	}
	if m.sealer == nil {
		return ErrSecretsUnavailable
	}
	id := RecordID(m.key)
	sealed, err := secrets.SealGenericSecret(m.sealer, id, []byte(in.Value))
	if err != nil {
		return wrap(ErrSecretsUnavailable, err)
	}
	rec := secrets.GenericSecret{
		ID:           id,
		ScopeTeamID:  m.key,
		Name:         SecretName,
		SealedSecret: sealed,
		AllowedHosts: []string{host},
		CreatedBy:    in.CreatedBy,
		CreatedAt:    m.now(),
	}
	// Two attempts: a replace that finds the record gone (deleted in
	// between) creates it; a create that loses to a concurrent first save
	// becomes a replace of the winner's record.
	for attempt := 0; attempt < 2; attempt++ {
		cur, gerr := m.store.Get(ctx, id)
		switch {
		case gerr == nil:
			rec.CreatedBy, rec.CreatedAt = cur.CreatedBy, cur.CreatedAt
			uerr := m.store.Update(ctx, rec)
			if uerr == nil {
				return nil
			}
			if errors.Is(uerr, secrets.ErrGenericSecretNotFound) {
				continue
			}
			return wrap(ErrSecretsUnavailable, uerr)
		case errors.Is(gerr, secrets.ErrGenericSecretNotFound):
			cerr := m.store.Create(ctx, rec)
			if cerr == nil {
				return nil
			}
			if _, again := m.store.Get(ctx, id); again == nil {
				continue
			}
			return wrap(ErrSecretsUnavailable, cerr)
		default:
			return wrap(ErrSecretsUnavailable, gerr)
		}
	}
	return wrap(ErrSecretsUnavailable, errors.New("the token record kept changing while it was written"))
}

// IsSet reports whether the token record exists: the only thing the API
// shows about a token. It says nothing about validity or openability.
func (m *Manager) IsSet(ctx context.Context) (bool, error) {
	_, err := m.store.Get(ctx, RecordID(m.key))
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, secrets.ErrGenericSecretNotFound):
		return false, nil
	default:
		return false, wrap(ErrSecretsUnavailable, err)
	}
}

// Open reads the record and opens the sealed value for one request. Nothing
// is cached: the next call reads the store again, so a replacement takes
// effect on the next call. Failures: ErrNotSet (no record), ErrUnreadable
// (the blob does not open under this key and this record id),
// ErrSecretsUnavailable (the store or the sealing mechanism is unavailable).
func (m *Manager) Open(ctx context.Context) (Credential, error) {
	rec, err := m.store.Get(ctx, RecordID(m.key))
	switch {
	case err == nil:
	case errors.Is(err, secrets.ErrGenericSecretNotFound):
		return Credential{}, ErrNotSet
	default:
		return Credential{}, wrap(ErrSecretsUnavailable, err)
	}
	if m.sealer == nil {
		return Credential{}, ErrSecretsUnavailable
	}
	pt, err := secrets.OpenGenericSecret(m.sealer, rec.ID, rec.SealedSecret)
	if err != nil {
		if errors.Is(err, secrets.ErrSealedFormat) || errors.Is(err, secrets.ErrSealedVersion) || errors.Is(err, secrets.ErrSealedAuthenticate) {
			return Credential{}, wrap(ErrUnreadable, err)
		}
		return Credential{}, wrap(ErrSecretsUnavailable, err)
	}
	if len(pt) == 0 {
		return Credential{}, ErrUnreadable
	}
	value := string(pt)
	m.redactor.Add(value)
	return Credential{value: value, hosts: append([]string(nil), rec.AllowedHosts...), stamp: stampOf(rec.SealedSecret)}, nil
}

// Unchanged reports whether the record still holds the very blob c was opened
// from. After a 401 the pass rereads the record and compares: a changed (or
// deleted) record means the token was replaced while the call was in flight,
// so the pass ends with an error and does not suspend the binding.
func (m *Manager) Unchanged(ctx context.Context, c Credential) (bool, error) {
	rec, err := m.store.Get(ctx, RecordID(m.key))
	switch {
	case err == nil:
		return stampOf(rec.SealedSecret) == c.stamp, nil
	case errors.Is(err, secrets.ErrGenericSecretNotFound):
		return false, nil
	default:
		return false, wrap(ErrSecretsUnavailable, err)
	}
}

// Delete removes the token record. It is safe when there is none.
func (m *Manager) Delete(ctx context.Context) error {
	err := m.store.Delete(ctx, RecordID(m.key))
	if err == nil || errors.Is(err, secrets.ErrGenericSecretNotFound) {
		return nil
	}
	return wrap(ErrSecretsUnavailable, err)
}

// stampOf identifies a stored blob without revealing anything of the value:
// a sealed blob is random per sealing, so even a replacement by the same
// value gets a new stamp.
func stampOf(sealed []byte) string {
	sum := sha256.Sum256(sealed)
	return hex.EncodeToString(sum[:8])
}

// String keeps a Manager from printing anything but its identity.
func (m *Manager) String() string { return fmt.Sprintf("weeek token manager (%s)", RecordID(m.key)) }
