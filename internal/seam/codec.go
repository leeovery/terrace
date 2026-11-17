package seam

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"time"
)

// line is an entry as a run's events file holds it.
type line struct {
	Type    Type           `json:"type"`
	Time    time.Time      `json:"time"`
	Payload jsontext.Value `json:"payload"`
}

// codec is the stored form's: times in UTC, durations in seconds, and a stray
// byte of invalid UTF-8 in the tools' output replaced rather than refused.
var codec = json.JoinOptions(
	json.WithMarshalers(json.JoinMarshalers(
		json.MarshalToFunc(func(enc *jsontext.Encoder, t time.Time) error {
			return enc.WriteToken(jsontext.String(t.UTC().Format(time.RFC3339Nano)))
		}),
		json.MarshalToFunc(func(enc *jsontext.Encoder, d time.Duration) error {
			return enc.WriteToken(jsontext.Float(d.Seconds()))
		}),
	)),
	json.WithUnmarshalers(json.UnmarshalFromFunc(decodeSeconds)),
	jsontext.AllowInvalidUTF8(true),
)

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
	*d = time.Duration(math.Round(s * float64(time.Second)))
	return nil
}

// MarshalEntry is e as one line of a run's events file, without its newline:
// an object of its type, its time and its payload.
func MarshalEntry(e Entry) ([]byte, error) {
	if e.Event == nil {
		return nil, errors.New("encode entry: no event")
	}
	payload, err := json.Marshal(e.Event, codec)
	if err != nil {
		return nil, fmt.Errorf("encode %s: %w", e.Event.Type(), err)
	}
	b, err := json.Marshal(line{Type: e.Event.Type(), Time: e.Time, Payload: payload}, codec)
	if err != nil {
		return nil, fmt.Errorf("encode %s: %w", e.Event.Type(), err)
	}
	return b, nil
}

// UnmarshalEntry reads one line of a run's events file, refusing an event
// type or a value it doesn't know.
func UnmarshalEntry(b []byte) (Entry, error) {
	var l line
	if err := json.Unmarshal(b, &l, codec); err != nil {
		return Entry{}, fmt.Errorf("decode entry: %w", err)
	}
	ev, err := decodePayload(l.Type, l.Payload)
	if err != nil {
		return Entry{}, err
	}
	return Entry{Time: l.Time, Event: ev}, nil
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
	case TypeAnswered:
		return decode[Answered](b)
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
	return nil, fmt.Errorf("decode entry: event type %q: %w", t, ErrUnknownValue)
}

func decode[E Event](b jsontext.Value) (Event, error) {
	var e E
	if err := json.Unmarshal(b, &e, codec); err != nil {
		return nil, fmt.Errorf("decode %s: %w", e.Type(), err)
	}
	return e, nil
}
