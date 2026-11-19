package seam

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/unit"
)

// line is an entry as a run's events file holds it. Its type is read as a
// string, so a type this terrace doesn't know is told apart from a line it
// can't read.
type line struct {
	Type    string         `json:"type"`
	Time    time.Time      `json:"time"`
	Payload jsontext.Value `json:"payload"`
}

// MaxDuration is the longest duration the record keeps, either way: a
// hundred years, a whole number of seconds a float holds exactly, so every
// duration within it reads back within it.
const MaxDuration = 100 * 8766 * time.Hour

// ErrNoTime is returned, wrapped, for an entry with no time.
var ErrNoTime = errors.New("an entry has a time")

// ErrTimeOutOfRange is returned, wrapped, for a time whose year in UTC is
// one RFC 3339 can't write: before 0 or after 9999.
var ErrTimeOutOfRange = errors.New("a time falls in the years 0 to 9999, in UTC")

// inRange refuses t with ErrTimeOutOfRange where its year in UTC is one
// RFC 3339 can't write.
func inRange(t time.Time) error {
	if y := t.UTC().Year(); y < 0 || y > 9999 {
		return fmt.Errorf("time %v: %w", t, ErrTimeOutOfRange)
	}
	return nil
}

// decodeTime reads an RFC 3339 time, refusing one inRange refuses.
func decodeTime(dec *jsontext.Decoder, t *time.Time) error {
	tok, err := dec.ReadToken()
	if err != nil {
		return err
	}
	if tok.Kind() != '"' {
		return fmt.Errorf("time: a %s, not a string", tok.Kind())
	}
	var parsed time.Time
	if err := parsed.UnmarshalText([]byte(tok.String())); err != nil {
		return err
	}
	if err := inRange(parsed); err != nil {
		return err
	}
	*t = parsed
	return nil
}

// codec is the stored form's: times in UTC within the years 0 to 9999,
// durations in seconds within MaxDuration, unit paths, verbs and levels as
// their text, each refused where it isn't one, and a stray byte of invalid
// UTF-8 in the tools' output replaced rather than refused.
var codec = json.JoinOptions(
	json.WithMarshalers(json.JoinMarshalers(
		json.MarshalToFunc(func(enc *jsontext.Encoder, t time.Time) error {
			if err := inRange(t); err != nil {
				return err
			}
			return enc.WriteToken(jsontext.String(t.UTC().Format(time.RFC3339Nano)))
		}),
		json.MarshalToFunc(func(enc *jsontext.Encoder, d time.Duration) error {
			if d > MaxDuration || d < -MaxDuration {
				return fmt.Errorf("duration %v: out of range", d)
			}
			return enc.WriteToken(jsontext.Float(d.Seconds()))
		}),
		textMarshaler(func(p unit.Path) (string, error) {
			if p.IsZero() {
				return "", unit.ErrInvalidPath
			}
			return p.String(), nil
		}),
		textMarshaler(func(v config.Verb) (string, error) {
			_, err := config.ParseVerb(string(v))
			return string(v), err
		}),
		textMarshaler(func(l config.Level) (string, error) {
			_, err := config.ParseLevel(string(l))
			return string(l), err
		}),
	)),
	json.WithUnmarshalers(json.JoinUnmarshalers(
		json.UnmarshalFromFunc(decodeTime),
		json.UnmarshalFromFunc(decodeSeconds),
		textUnmarshaler(unit.ParsePath),
		textUnmarshaler(config.ParseVerb),
		textUnmarshaler(config.ParseLevel),
	)),
	jsontext.AllowInvalidUTF8(true),
)

// textMarshaler writes a T as the JSON string text gives it, refusing a T
// text refuses.
func textMarshaler[T any](text func(T) (string, error)) *json.Marshalers {
	return json.MarshalToFunc(func(enc *jsontext.Encoder, v T) error {
		s, err := text(v)
		if err != nil {
			return err
		}
		return enc.WriteToken(jsontext.String(s))
	})
}

// textUnmarshaler reads a T from a JSON string through parse.
func textUnmarshaler[T any](parse func(string) (T, error)) *json.Unmarshalers {
	return json.UnmarshalFromFunc(func(dec *jsontext.Decoder, v *T) error {
		tok, err := dec.ReadToken()
		if err != nil {
			return err
		}
		if tok.Kind() != '"' {
			return fmt.Errorf("%T: a %s, not a string", *v, tok.Kind())
		}
		parsed, err := parse(tok.String())
		if err != nil {
			return err
		}
		*v = parsed
		return nil
	})
}

func decodeSeconds(dec *jsontext.Decoder, d *time.Duration) error {
	tok, err := dec.ReadToken()
	if err != nil {
		return err
	}
	if tok.Kind() != '0' {
		return fmt.Errorf("duration %s: not a number of seconds", tok.Kind())
	}
	s, err := tok.Float()
	if err != nil {
		return err
	}
	ns := math.Round(s * float64(time.Second))
	if math.Abs(ns) > float64(MaxDuration) {
		return fmt.Errorf("duration of %g seconds: out of range", s)
	}
	*d = time.Duration(ns)
	return nil
}

// MarshalEntry is e as one line of a run's events file, without its newline:
// an object of its type, its time and its payload. It refuses an entry
// UnmarshalEntry couldn't read back.
func MarshalEntry(e Entry) ([]byte, error) {
	b, _, err := EncodeEntry(e)
	return b, err
}

// EncodeEntry is MarshalEntry's line for e, and the entry UnmarshalEntry
// reads back from it: its times in UTC, with no monotonic reading.
func EncodeEntry(e Entry) ([]byte, Entry, error) {
	if e.Event == nil {
		return nil, Entry{}, errors.New("encode entry: no event")
	}
	if err := check(e.Event); err != nil {
		return nil, Entry{}, fmt.Errorf("encode %s: %w", e.Event.Type(), err)
	}
	payload, err := json.Marshal(e.Event, codec)
	if err != nil {
		return nil, Entry{}, fmt.Errorf("encode %s: %w", e.Event.Type(), err)
	}
	b, err := json.Marshal(line{Type: string(e.Event.Type()), Time: e.Time, Payload: payload}, codec)
	if err != nil {
		return nil, Entry{}, fmt.Errorf("encode %s: %w", e.Event.Type(), err)
	}
	back, err := UnmarshalEntry(b)
	if err != nil {
		return nil, Entry{}, fmt.Errorf("encode %s: it wouldn't read back: %w", e.Event.Type(), err)
	}
	return b, back, nil
}

// UnmarshalEntry reads one line of a run's events file, refusing an event
// type or a value it doesn't know: an event type with ErrUnknownType, which
// a reader can pass over, as a later terrace may write one.
func UnmarshalEntry(b []byte) (Entry, error) {
	var l line
	if err := json.Unmarshal(b, &l, codec); err != nil {
		return Entry{}, fmt.Errorf("decode entry: %w", err)
	}
	t, err := lineType(l.Type)
	if err != nil {
		return Entry{}, err
	}
	if l.Time.IsZero() {
		return Entry{}, fmt.Errorf("decode entry: %w", ErrNoTime)
	}
	ev, err := decodePayload(t, l.Payload)
	if err != nil {
		return Entry{}, err
	}
	return Entry{Time: l.Time, Event: ev}, nil
}

// lineType is a line's event type, refusing none with ErrUnknownValue, and
// one this terrace doesn't know with ErrUnknownType, before anything else in
// the line is judged.
func lineType(s string) (Type, error) {
	if s == "" {
		return "", fmt.Errorf("decode entry: no event type: %w", ErrUnknownValue)
	}
	t, err := ParseType(s)
	if err != nil {
		return "", fmt.Errorf("decode entry: %q: %w", s, ErrUnknownType)
	}
	return t, nil
}

func decodePayload(t Type, b jsontext.Value) (Event, error) {
	switch t {
	case TypeRunStarted:
		return decode[RunStarted](b)
	case TypeUnitStarted:
		return decode[UnitStarted](b)
	case TypeUnitOutput:
		return decode[UnitOutput](b)
	case TypeUnitPlanned:
		return decode[UnitPlanned](b)
	case TypeUnitApplied:
		return decode[UnitApplied](b)
	case TypeUnitFailed:
		return decode[UnitFailed](b)
	case TypeUnitSkipped:
		return decode[UnitSkipped](b)
	case TypeUnitExcluded:
		return decode[UnitExcluded](b)
	case TypeProgress:
		return decode[Progress](b)
	case TypeSummary:
		return decode[Summary](b)
	case TypeNoteAttached:
		return decode[NoteAttached](b)
	case TypeApprovalWaiting:
		return decode[ApprovalWaiting](b)
	case TypeApplyStarted:
		return decode[ApplyStarted](b)
	case TypeAnswered:
		return decode[Answered](b)
	case TypeClickHeld:
		return decode[ClickHeld](b)
	case TypeCancelRequested:
		return decode[CancelRequested](b)
	case TypeSignInStarted:
		return decode[SignInStarted](b)
	case TypeSignedIn:
		return decode[SignedIn](b)
	case TypeRoundFinished:
		return decode[RoundFinished](b)
	case TypeRunFinished:
		return decode[RunFinished](b)
	}
	return nil, fmt.Errorf("decode entry: %q: %w", t, ErrUnknownType)
}

// decode reads b as an E. A field b leaves out reads as its zero value,
// which the encoder refuses where it names no member, so an event is read
// only where it can be written again.
func decode[E Event](b jsontext.Value) (Event, error) {
	var e E
	if err := json.Unmarshal(b, &e, codec); err != nil {
		return nil, fmt.Errorf("decode %s: %w", e.Type(), err)
	}
	if err := json.MarshalWrite(io.Discard, e, codec); err != nil {
		return nil, fmt.Errorf("decode %s: %w", e.Type(), err)
	}
	if err := check(e); err != nil {
		return nil, fmt.Errorf("decode %s: %w", e.Type(), err)
	}
	return e, nil
}

// check refuses an event whose fields don't fit together, which the codec,
// reading each field alone, can't see.
func check(e Event) error {
	switch e := e.(type) {
	case Answered:
		return e.check()
	case ClickHeld:
		return e.check()
	}
	return nil
}
