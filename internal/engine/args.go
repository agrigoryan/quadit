// Reading a change's arguments strictly, with priorities and estimates by
// name.

package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
)

// idArgs are the arguments of a change that names one row by its id.
type idArgs struct {
	ID string `json:"id" quadit:"required,handler"`
}

// args decodes the change's arguments into v, a pointer to the change's
// argument struct. Unknown fields are refused, so a misspelled field is an
// error and not a silent no-op; so is a required argument left out (see
// Required).
func (c *cx) args(v any) error {
	raw := c.change.Args
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = []byte("{}")
	}
	raw, err := numbersByName(raw)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return c.argsRefusal(v, err)
	}
	s := reflect.ValueOf(v).Elem()
	for i := range s.NumField() {
		f := s.Type().Field(i)
		if required, byHandler := requiredTag(f); required && !byHandler && s.Field(i).IsZero() {
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			return invalid(name, "%s is required", name)
		}
	}
	return nil
}

// Required reports whether a change's argument must be sent: whether a
// change without it is always refused. Its struct field is tagged
// quadit:"required", and the engine then refuses the change before its
// handler runs, with "<name> is required". A field tagged
// quadit:"required,handler" is just as required, but its handler refuses it
// itself: in words of its own ("a label needs a name"), or after checks that
// come first, whose order callers see. An argument needed only sometimes
// (one of two, or only with another) is not tagged.
func Required(f reflect.StructField) bool {
	required, _ := requiredTag(f)
	return required
}

func requiredTag(f reflect.StructField) (required, byHandler bool) {
	opts := strings.Split(f.Tag.Get("quadit"), ",")
	return opts[0] == "required", slices.Contains(opts[1:], "handler")
}

// namedTwice is an argument the arguments raw name twice, in any case, as
// Go's decoder matches names to fields ("value" and "Value"), or "" when
// none is. The decoder would take one of them, and an approval compare
// another.
func namedTwice(raw json.RawMessage) string {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return ""
	}
	var seen []string
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return ""
		}
		name, _ := t.(string)
		if slices.ContainsFunc(seen, func(s string) bool { return strings.EqualFold(s, name) }) {
			return name
		}
		seen = append(seen, name)
		var skip json.RawMessage
		if dec.Decode(&skip) != nil {
			return ""
		}
	}
	return ""
}

// digestSecrets is a change's arguments with each secret one
// (core.IsSecretArg) set to a keyed digest of it
// (core.DigestMark): what an approval keeps, and what the change sent later
// is compared by. One left empty stays as it is.
func (e *Engine) digestSecrets(changeType string, raw json.RawMessage) (json.RawMessage, error) {
	var args map[string]json.RawMessage
	if len(core.SecretArgs[changeType]) == 0 || json.Unmarshal(raw, &args) != nil {
		return raw, nil //nolint:nilerr // not an object: the strict decoder refuses it in a caller's words
	}
	digested := false
	for k, v := range args {
		var compact bytes.Buffer
		if !core.IsSecretArg(changeType, k) || json.Compact(&compact, v) != nil {
			continue
		}
		if s := compact.String(); s == "null" || s == `""` {
			continue
		}
		if e.secrets == nil {
			return nil, errNoSealer
		}
		// A string by what it holds, however its JSON escapes it ("caf\u00e9"
		// is "café"); anything else by its JSON, marked apart.
		of := "json:" + compact.String()
		if s, ok := decodedString(v); ok {
			of = "string:" + s
		}
		digest, err := json.Marshal(core.DigestMark + e.secrets.Digest(of))
		if err != nil {
			return nil, err
		}
		args[k], digested = digest, true
	}
	if !digested {
		return raw, nil
	}
	return json.Marshal(args)
}

// decodedString is a JSON string's text, and whether v is one.
func decodedString(v json.RawMessage) (string, bool) {
	var s string
	return s, json.Unmarshal(v, &s) == nil
}

// argsRefusal says in a caller's words what was wrong with the arguments:
// a field the change does not have, or a value of the wrong kind.
func (c *cx) argsRefusal(v any, err error) error {
	if name, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		name = strings.Trim(name, `"`)
		allowed := jsonFields(v)
		return &Error{Code: CodeInvalid, Field: name, Message: fmt.Sprintf("%s has no field %q", c.change.Type, name),
			Allowed: allowed, Nearest: nearest(name, allowed)}
	}
	te, ok := errors.AsType[*json.UnmarshalTypeError](err)
	if !ok {
		return invalid("args", "%s: %v", c.change.Type, err)
	}
	field := te.Field
	if i := strings.LastIndex(field, "."); i >= 0 && !strings.Contains(field, "[") {
		field = field[i+1:]
	}
	field = strings.TrimSuffix(strings.TrimSuffix(field, ".V"), ".Value")
	if field == "" || field == "V" || field == "Value" {
		return &Error{Code: CodeInvalid, Field: "args", Message: fmt.Sprintf("%s: its arguments are %s, and %s was given", c.change.Type, jsonKind(te.Type), jsonGiven(te.Value)),
			Allowed: jsonFields(v)}
	}
	return &Error{Code: CodeInvalid, Field: field, Message: fmt.Sprintf("%s: %s takes %s, and was given %s", c.change.Type, field, jsonTakes(te), jsonGiven(te.Value)),
		Allowed: jsonFields(v)}
}

// PriorityNames are a priority's names, by its number.
var PriorityNames = []string{"none", "urgent", "high", "medium", "low"}

// namedNumbers are the arguments a change takes by name as well as by
// number, with the number a name stands for and what to say of one that
// stands for none: a priority ("high"), and an estimate, which may be a
// T-shirt size ("M") on any project, or a number written as text.
var namedNumbers = []struct {
	arg     string
	number  func(name string) (int, bool)
	allowed []string
	refusal string
}{
	{"priority", func(name string) (int, bool) {
		n := slices.IndexFunc(PriorityNames, func(known string) bool { return strings.EqualFold(strings.TrimSpace(name), known) })
		return n, n >= 0
	}, PriorityNames, "unknown priority %q"},
	{"estimate", core.EstimatePoints, core.TShirtSizes, "unknown estimate %q: an estimate is a number of points or a T-shirt size"},
}

// numbersByName lets each of namedNumbers be written by name, turning the
// name into its number, and says what the names are when one is
// misspelled.
func numbersByName(raw json.RawMessage) (json.RawMessage, error) {
	var args map[string]json.RawMessage
	changed := false
	for _, named := range namedNumbers {
		if !bytes.Contains(raw, []byte(`"`+named.arg+`"`)) {
			continue
		}
		if args == nil {
			if err := json.Unmarshal(raw, &args); err != nil {
				return raw, nil //nolint:nilerr // not an object: the strict decoder after this refuses it in a caller's words
			}
		}
		var name *string
		if err := json.Unmarshal(args[named.arg], &name); err != nil || name == nil {
			continue // a number, null, or not there: as it is
		}
		n, ok := named.number(*name)
		if !ok {
			return nil, &Error{Code: CodeInvalid, Field: named.arg, Message: fmt.Sprintf(named.refusal, *name),
				Allowed: named.allowed, Nearest: nearest(*name, named.allowed)}
		}
		args[named.arg] = json.RawMessage(strconv.Itoa(n))
		changed = true
	}
	if !changed {
		return raw, nil
	}
	return json.Marshal(args)
}
