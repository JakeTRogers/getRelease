package config

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// kind is the types a key's values can have.
type kind interface {
	string | int | bool | []string
}

// Key is a config key that code reads as a T, and what it reads the key's
// value with. The keys are the variables declared in table.go.
type Key[T any] struct {
	entry *entry
}

// Name returns the key's name, as the config file and `config set` spell it.
func (k Key[T]) Name() string {
	return k.entry.name
}

// In returns the key's value in cfg.
func (k Key[T]) In(cfg *Config) T {
	value, _ := cfg.values[k.entry.name].read.(T)
	return value
}

// declaration is what a config key whose values have the type T is declared
// with, in table.go.
type declaration[T kind] struct {
	// name is the key's name, with a dot after the name of a group.
	name string
	// description says what the key is for, to shell completion.
	description string
	// secret keeps the key's value out of what Show, Get and Set return.
	secret bool
	// fallback is the key's default.
	fallback T
	// rule is what the key asks of its values; the zero rule asks nothing.
	rule rule[T]
}

// rule is what a key asks of its values. Set and Load ask different things:
// Set can refuse a value, while Load has to make do with what the config file
// or the environment already holds.
type rule[T kind] struct {
	// set checks a value given to Set and returns it in the form to store.
	// An error rejects the value.
	set func(value T) (T, error)
	// load returns a value from the environment, the config file or the
	// default in the form the key is read in. It returns an error when no
	// use can be made of the value.
	load func(value T) (loaded T, err error)
}

// effective is the value of a key in the effective config.
type effective struct {
	// shown is the value as Show and Get give it out, in the type the config
	// file holds it in.
	shown any
	// read is the value as code reads it with the Key. It is shown, unless
	// the key was declared to be read as another type.
	read any
}

// entry is a declared key as the table holds it: with the type of its values
// erased, so that keys of every type share the table.
type entry struct {
	name        string
	description string
	secret      bool
	fallback    any
	// fromText reads the key's value from text: a GETRELEASE_* variable or
	// an argument of `config set`.
	fromText func(raw string) (any, error)
	// fromFile returns the key's value given what the config file holds for
	// it, or the default.
	fromFile func(value any) (any, error)
	// onSet and onLoad apply the key's rule. onLoad says what it ignored of
	// the value it was given as warnings.
	onSet  func(value any) (any, error)
	onLoad func(value any) (loaded effective, warnings []string, err error)
}

// envName returns the name of the environment variable that overrides the
// key: GETRELEASE_ASSETPREFERENCES_OS for assetPreferences.os.
func (e *entry) envName() string {
	return "GETRELEASE_" + strings.ToUpper(strings.ReplaceAll(e.name, ".", "_"))
}

// Redacted stands in for the value of a secret key wherever it is given out.
const Redacted = "<redacted>"

// shown returns value as Show, Get and Set give it out: Redacted in place of
// the value of a secret key that has one.
func (e *entry) shown(value any) any {
	if e.secret && !reflect.ValueOf(value).IsZero() {
		return Redacted
	}
	return value
}

// table holds every declared key, in the order of their declarations.
var table []*entry

// keyNamed returns the key called name, in any case.
func keyNamed(name string) (*entry, error) {
	for _, k := range table {
		if strings.EqualFold(k.name, name) {
			return k, nil
		}
	}
	return nil, unknownKey(name)
}

// canonical returns name as the table spells it, when name is, in any case,
// the name of a key or of a group of keys.
func canonical(name string) (string, error) {
	for _, k := range table {
		rest, ok := cutPrefixFold(k.name, name)
		if ok && (rest == "" || rest[0] == '.') {
			return k.name[:len(name)], nil
		}
	}
	return "", unknownKey(name)
}

// cutPrefixFold returns s without the leading prefix, which it matches in
// any case, and reports whether s started with it.
func cutPrefixFold(s, prefix string) (rest string, found bool) {
	if len(s) < len(prefix) || !strings.EqualFold(s[:len(prefix)], prefix) {
		return s, false
	}
	return s[len(prefix):], true
}

// KeyInfo names a key and says what it is for.
type KeyInfo struct {
	Name        string
	Description string
}

// Keys describes every key, in the order the table declares them.
func Keys() []KeyInfo {
	keys := make([]KeyInfo, len(table))
	for i, k := range table {
		keys[i] = KeyInfo{Name: k.name, Description: k.description}
	}
	return keys
}

// unknownKey is the error for a name that is no key's.
func unknownKey(name string) error {
	return fmt.Errorf("unknown config key: %s", name)
}

// declare adds a key to the table and returns it. Code reads the key's value
// in the type the config file holds it in.
func declare[T kind](d declaration[T]) Key[T] {
	return declareAs(d, func(loaded T) (T, T, []string) { return loaded, loaded, nil })
}

// declareAs adds a key to the table and returns it, as declare does, for a
// key that code reads as an R where the config file holds a T. read turns a
// value the key's rule has loaded into the R. It also returns the value as
// Show and Get give it out, kept, and a warning for each part of the value
// that it left out of both.
func declareAs[T kind, R any](d declaration[T], read func(loaded T) (kept T, r R, warnings []string)) Key[R] {
	e := &entry{
		name:        d.name,
		description: d.description,
		secret:      d.secret,
		fallback:    d.fallback,
		fromText:    func(raw string) (any, error) { return parse[T](raw) },
		fromFile:    func(value any) (any, error) { return convert[T](value) },
		onSet: func(value any) (any, error) {
			if d.rule.set == nil {
				return value, nil
			}
			return d.rule.set(value.(T))
		},
		onLoad: func(value any) (effective, []string, error) {
			loaded := value.(T)
			if d.rule.load != nil {
				var err error
				if loaded, err = d.rule.load(loaded); err != nil {
					return effective{}, nil, err
				}
			}
			kept, r, warnings := read(loaded)
			return effective{shown: kept, read: r}, warnings, nil
		},
	}
	table = append(table, e)
	return Key[R]{entry: e}
}

// convert returns value as a T. A list in the config file arrives as a list
// of anything, and a scalar of another type is read as text, so that a quoted
// number is still a number.
func convert[T kind](value any) (T, error) {
	if typed, ok := value.(T); ok {
		return typed, nil
	}
	var out T
	switch items := value.(type) {
	case []any:
		list, ok := any(&out).(*[]string)
		if !ok {
			return out, fmt.Errorf("want a single value, found a list")
		}
		*list = make([]string, len(items))
		for i, item := range items {
			(*list)[i] = fmt.Sprint(item)
		}
		return out, nil
	case map[string]any:
		return out, fmt.Errorf("want a value, found a group of keys")
	}
	return parse[T](fmt.Sprint(value))
}

// parse reads a T from text.
func parse[T kind](raw string) (T, error) {
	var out T
	var err error
	switch target := any(&out).(type) {
	case *string:
		*target = raw
	case *int:
		if *target, err = strconv.Atoi(raw); err != nil {
			err = fmt.Errorf("%q is not a whole number", raw)
		}
	case *bool:
		if *target, err = strconv.ParseBool(raw); err != nil {
			err = fmt.Errorf("%q is not true or false", raw)
		}
	case *[]string:
		*target, err = parseList(raw)
	}
	return out, err
}

// parseList reads a list from text: a JSON array of strings, or its entries
// separated by commas. Nothing but spaces is the empty list.
func parseList(raw string) ([]string, error) {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "[") {
		var list []string
		if err := json.Unmarshal([]byte(trimmed), &list); err != nil {
			return nil, fmt.Errorf("parsing list: %w", err)
		}
		return list, nil
	}

	list := []string{}
	for entry := range strings.SplitSeq(trimmed, ",") {
		if entry = strings.TrimSpace(entry); entry != "" {
			list = append(list, entry)
		}
	}
	return list, nil
}
