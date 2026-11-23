package cloud

import (
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"time"
)

// Secret is a value that never prints: a key or a token. The value sits
// behind a pointer, which fmt prints as an address wherever it can't call
// Format, as inside an unexported field of a struct printed with %+v.
type Secret struct{ v *string }

const redacted = "[redacted]"

// NewSecret is s, kept secret.
func NewSecret(s string) Secret { return Secret{v: &s} }

// String is s redacted.
func (Secret) String() string { return redacted }

// GoString is s redacted, as %#v prints it.
func (Secret) GoString() string { return redacted }

// LogValue is s redacted, as a log prints it.
func (Secret) LogValue() slog.Value { return slog.StringValue(redacted) }

// Format prints s redacted, whatever the verb.
func (Secret) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(redacted)) }

// Reveal is the value itself, for the one call that sends it on.
func (s Secret) Reveal() string {
	if s.v == nil {
		return ""
	}
	return *s.v
}

// Present reports whether s holds a value.
func (s Secret) Present() bool { return s.Reveal() != "" }

// UnmarshalJSON reads a JSON string into s.
func (s *Secret) UnmarshalJSON(data []byte) error {
	var v string
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*s = NewSecret(v)
	return nil
}

// Keys are a role's temporary credentials, held in memory alone: the
// delete sign-in's, as a device sign-in takes them (spec 5.5.2). Every part
// is a Secret, so Keys never print.
type Keys struct {
	id, secret, token Secret
	expires           time.Time
}

// NewKeys are the keys id, secret and session token, which stop working
// at expires.
func NewKeys(id, secret, token string, expires time.Time) Keys {
	return Keys{id: NewSecret(id), secret: NewSecret(secret), token: NewSecret(token), expires: expires}
}

// Reveal is the keys themselves, for the one call that hands them on: the
// access key's ID, its secret and the session token.
func (k Keys) Reveal() (id, secret, token string) {
	return k.id.Reveal(), k.secret.Reveal(), k.token.Reveal()
}

// Expires is when the keys stop working.
func (k Keys) Expires() time.Time { return k.expires }

// Complete reports whether k holds a key, its secret and a session token.
func (k Keys) Complete() bool { return k.id.Present() && k.secret.Present() && k.token.Present() }

// Live reports whether k still work at now.
func (k Keys) Live(now time.Time) bool { return k.Complete() && now.Before(k.expires) }

// String is k redacted.
func (Keys) String() string { return redacted }

// GoString is k redacted, as %#v prints it.
func (Keys) GoString() string { return redacted }

// LogValue is k redacted, as a log prints it.
func (Keys) LogValue() slog.Value { return slog.StringValue(redacted) }

// Format prints k redacted, whatever the verb.
func (Keys) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(redacted)) }
