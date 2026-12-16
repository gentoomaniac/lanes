package api

import (
	"context"
	"slices"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"
)

// The settings of every login provider (OIDC, Google, GitHub) are text fields in server_settings
// named "<provider>_<field>" and may be fixed by the environment. This file holds the one
// implementation of reading them with that precedence and of validating, refusing and storing
// a PATCH of them; the provider files only say which fields they have and what else is valid.

// maxProviderFieldBytes caps every text field of a provider.
const maxProviderFieldBytes = 2048

// loadedField is one setting to read: the environment value wins over the stored one.
type loadedField struct {
	name    string
	key     string
	into    *string
	fromEnv string
}

// loadProviderFields fills the fields and returns the names of those the environment fixes.
func loadProviderFields(ctx context.Context, q querier, fields []loadedField) ([]string, error) {
	envFields := []string{}
	for _, field := range fields {
		if field.fromEnv != "" {
			*field.into = field.fromEnv
			envFields = append(envFields, field.name)
			continue
		}
		var err error
		if *field.into, err = getSetting(ctx, q, field.key, ""); err != nil {
			return nil, err
		}
	}
	return envFields, nil
}

// patchedField is one setting of a PATCH: nil leaves it as it is.
type patchedField struct {
	name  string
	key   string
	value *string
}

// providerPatch is the fields of one provider in a PATCH of the server settings.
type providerPatch struct {
	// providerID is the prefix of the field names in the API ("google_client_id") and the
	// provider of the pending logins.
	providerID string
	// label names the provider in the error text about a bad value.
	label  string
	fields []patchedField
}

func (p providerPatch) isChanging() bool {
	return slices.ContainsFunc(p.fields, func(f patchedField) bool { return f.value != nil })
}

// trim cuts the spaces around the fields in place and refuses text that is too long or has
// control characters.
func (p providerPatch) trim() error {
	for _, field := range p.fields {
		if field.value == nil {
			continue
		}
		*field.value = strings.TrimSpace(*field.value)
		if len(*field.value) > maxProviderFieldBytes || strings.IndexFunc(*field.value, unicode.IsControl) >= 0 {
			return badRequest(p.label + " settings must be short and contain no control characters")
		}
	}
	return nil
}

// refuseEnvFields fails for a field the environment fixes, so that an admin does not store a
// value that would never take effect.
func (p providerPatch) refuseEnvFields(envFields []string) error {
	for _, field := range p.fields {
		if field.value != nil && slices.Contains(envFields, field.name) {
			return badRequest(p.providerID + "_" + field.name + " is set by the environment and cannot be changed here")
		}
	}
	return nil
}

// lockProviderSettings takes the transaction lock that orders a change of the provider's
// settings against the callbacks that use them: a change holds it exclusively until it commits,
// a callback shares it as its last lock, after the user and the session, and holds it through
// its commit.
func lockProviderSettings(ctx context.Context, tx pgx.Tx, providerID string, isExclusive bool) error {
	lock := "pg_advisory_xact_lock_shared"
	if isExclusive {
		lock = "pg_advisory_xact_lock"
	}
	_, err := tx.Exec(ctx, `SELECT `+lock+`(hashtextextended('provider_settings:' || $1, 0))`, providerID)
	return err
}

// lockProviderChanges is the first thing a change of the server settings does after its user and
// session locks, before it writes any setting (whose own lock would otherwise be held while it
// waits here): it locks exclusively, in the order of loginProviderIDs, every provider whose
// settings it changes, or all of them when it changes the public URL, which is part of every
// redirect address and decides whether a provider is enabled. patches are in that order too.
func lockProviderChanges(ctx context.Context, tx pgx.Tx, patches []providerPatch, isPublicURLChanging bool) error {
	for _, p := range patches {
		if !isPublicURLChanging && !p.isChanging() {
			continue
		}
		if err := lockProviderSettings(ctx, tx, p.providerID, true); err != nil {
			return err
		}
	}
	return nil
}

// storeProviderSettings writes the fields that are set. Pending logins of this provider are
// dropped: they started under the old settings. Those of the other providers are not touched.
// The provider is locked already (lockProviderChanges): a callback that read the old settings
// and is still waiting for the provider finds them changed under its shared lock (see
// requireSettingsInForce).
func storeProviderSettings(ctx context.Context, tx pgx.Tx, actorID string, p providerPatch) error {
	if p.isChanging() {
		if _, err := tx.Exec(ctx, `DELETE FROM oidc_logins WHERE provider = $1`, p.providerID); err != nil {
			return err
		}
	}
	for _, field := range p.fields {
		if field.value == nil {
			continue
		}
		if err := setSetting(ctx, tx, field.key, *field.value, actorID); err != nil {
			return err
		}
	}
	return nil
}
