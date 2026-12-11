package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"reflect"
	"strings"

	"github.com/spf13/viper"
)

// Store is the config in the three places a key's value can come from: its
// GETRELEASE_* environment variable, then the config file, then its default.
type Store struct {
	path      string
	lookupEnv func(string) (string, bool)
	// settings layers the config file's settings over the defaults.
	settings *viper.Viper
}

// Open reads the config file at path. A file that does not exist is not an
// error: every key then has its default. lookupEnv looks up an environment
// variable, as os.LookupEnv does.
func Open(path string, lookupEnv func(string) (string, bool)) (*Store, error) {
	s := &Store{path: path, lookupEnv: lookupEnv}
	if err := s.read(); err != nil {
		return nil, err
	}
	return s, nil
}

// read reads the config file over the defaults.
func (s *Store) read() error {
	settings := viper.New()
	for _, k := range table {
		settings.SetDefault(k.name, k.fallback)
	}
	settings.SetConfigFile(s.path)
	settings.SetConfigType("yaml")
	if err := settings.ReadInConfig(); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("reading config file: %w", err)
	}
	s.settings = settings
	return nil
}

// Path returns the location of the config file.
func (s *Store) Path() string {
	return s.path
}

// Change is what Set did to a key.
type Change struct {
	// Key is the key's name.
	Key string
	// Value is the value written to the config file, or Redacted for the
	// value of a secret key.
	Value any
	// Normalized reports whether the key's rule wrote the value in another
	// form than the one given.
	Normalized bool
}

// Set gives the key called name, in any case, the value raw reads as for the
// type of the key. It writes that one key to the config file, leaving the
// file's other entries as they are, and the Store reads the new value from
// then on. Defaults and values from the environment are never written:
// GETRELEASE_TOKEN would otherwise leak into the file, and a default written
// down would hide a later change to that default.
func (s *Store) Set(name, raw string) (Change, error) {
	k, err := keyNamed(name)
	if err != nil {
		return Change{}, err
	}
	given, err := k.fromText(raw)
	if err != nil {
		return Change{}, fmt.Errorf("setting %s: %w", k.name, err)
	}
	value, err := k.onSet(given)
	if err != nil {
		return Change{}, fmt.Errorf("setting %s: %w", k.name, err)
	}
	if err := s.update(func(settings map[string]any) { setNestedKey(settings, strings.Split(k.name, "."), value) }); err != nil {
		return Change{}, err
	}
	return Change{Key: k.name, Value: k.shown(value), Normalized: !reflect.DeepEqual(given, value)}, nil
}

// Reset takes the key called name, in any case, or every key of the group
// called name, out of the config file, so that the default applies again. It
// returns the name as the table spells it.
func (s *Store) Reset(name string) (string, error) {
	name, err := canonical(name)
	if err != nil {
		return "", err
	}
	if err := s.update(func(settings map[string]any) { unsetNestedKey(settings, strings.Split(name, ".")) }); err != nil {
		return "", err
	}
	return name, nil
}

// Remove deletes the config file, so that every default applies again.
func (s *Store) Remove() error {
	if err := os.Remove(s.path); err != nil {
		return fmt.Errorf("removing config file: %w", err)
	}
	return s.read()
}

// update changes the config file's settings with mutate, writes the file and
// reads it again.
func (s *Store) update(mutate func(settings map[string]any)) error {
	settings, err := readConfigFile(s.path)
	if err != nil {
		return err
	}
	mutate(settings)
	if err := writeConfigFile(s.path, settings); err != nil {
		return err
	}
	return s.read()
}

// Config is the effective config: the value of every key, in the form its
// rule gives it. Read a value with its key, as in Cooldown.In(cfg).
type Config struct {
	values map[string]effective
	// Warnings says what Load ignored of the values it found, such as a
	// malformed trustedOwners entry.
	Warnings []string
}

// Show returns the value of every key by its name, with Redacted in place of
// the value of a secret key. The keys of a group are in a map under the name
// of the group.
func (c *Config) Show() map[string]any {
	return c.group("")
}

// Get returns the value of the key called name, in any case, or the values
// of the group of keys called name by the rest of their names. Redacted
// takes the place of the value of a secret key.
func (c *Config) Get(name string) (any, error) {
	if k, err := keyNamed(name); err == nil {
		return k.shown(c.values[k.name].shown), nil
	}
	group := c.group(name + ".")
	if len(group) == 0 {
		return nil, unknownKey(name)
	}
	return group, nil
}

// group returns the values of the keys whose names start with prefix, in any
// case, by the rest of their names.
func (c *Config) group(prefix string) map[string]any {
	group := map[string]any{}
	for _, k := range table {
		rest, ok := cutPrefixFold(k.name, prefix)
		if !ok || rest == "" {
			continue
		}
		setNestedKey(group, strings.Split(rest, "."), k.shown(c.values[k.name].shown))
	}
	return group
}

// Load returns the effective config. It fails when a value in the config
// file or the environment cannot be read as the type of its key.
func (s *Store) Load() (*Config, error) {
	cfg := &Config{values: make(map[string]effective, len(table))}
	for _, k := range table {
		found, source, err := s.find(k)
		if err != nil {
			return nil, err
		}
		loaded, warnings, err := k.onLoad(found)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", source, err)
		}
		cfg.values[k.name] = loaded
		cfg.Warnings = append(cfg.Warnings, warnings...)
	}
	return cfg, nil
}

// find returns the value of k before its rule is applied, and where it was
// found, for an error to name: in its environment variable when that is set
// and not empty, else in the config file, else its default.
func (s *Store) find(k *entry) (value any, source string, err error) {
	if raw, ok := s.lookupEnv(k.envName()); ok && raw != "" {
		source = k.envName()
		value, err = k.fromText(raw)
	} else {
		source = k.name + " in " + s.path
		value, err = k.fromFile(s.settings.Get(k.name))
	}
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", source, err)
	}
	return value, source, nil
}
