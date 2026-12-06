// Copyright 2026 The naja-go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package gpflag

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strconv"

	"github.com/naja-go/codec"
	"github.com/naja-go/gpflag/pkg/csv"
)

// Source says where a flag's current value came from.
type Source int

const (
	// SourceDefault is a flag still holding its default value.
	SourceDefault Source = iota
	// SourceFlag is a flag set on the command line or with FlagSet.Set.
	SourceFlag
	// SourceEnv is a flag set from an environment variable bound with BindEnv.
	SourceEnv
	// SourceConfig is a flag set from a value bound with BindConfig.
	SourceConfig
)

// String returns "default", "flag", "env" or "config".
func (s Source) String() string {
	switch s {
	case SourceDefault:
		return "default"
	case SourceFlag:
		return "flag"
	case SourceEnv:
		return "env"
	case SourceConfig:
		return "config"
	}

	return "Undefined source(" + strconv.Itoa(int(s)) + ")"
}

// binding is one place a flag looks for a value when it is not given on the
// command line: an environment variable, or a key passed to a getter.
type binding struct {
	source Source
	key    string
	get    func(key string) any // SourceConfig only
}

// BindEnv makes the flag take its value from the named environment variable
// when it is not given on the command line. It returns f, so that calls chain.
// A flag with more than one place to look binds each of them in turn:
//
//	fs.NewVar(&listen, "listen", ":8090", "address to listen on").
//		BindEnv("APP_LISTEN").
//		BindEnv("APP_PORT_LISTEN").
//		BindConfig(config.Get, "server.listen")
//
// The command line always comes first, then the bindings in the order they
// were made, then the flag's default. Parse uses the first binding that has a
// value, so the flag above reads $APP_LISTEN, then $APP_PORT_LISTEN, then
// server.listen, and keeps :8090 when none of them has a value. The order of
// the calls is the precedence, which makes a layered stack read top-down: the
// 12-factor shape binds the environment before the config file.
//
// An environment variable that is set to the empty string is a value, exactly
// as --listen= is a value on the command line, and is parsed the same way: it
// sets a string flag to "", replaces a list or a map with an empty one, and
// fails to parse for a bool or a number. A variable that is not set at all is
// what moves Parse on to the next binding.
//
// A value that is present but is not valid for the flag is an error: Parse
// reports it rather than looking at the next binding.
//
// The text is parsed as the flag's argument would be. Help output lists the
// variables and config keys after the flag's usage, in precedence order.
//
// BindEnv panics if name is empty, as this is a programmer error.
func (f *Flag) BindEnv(name string) *Flag {
	if name == "" {
		panic(fmt.Sprintf("gpflag: empty environment variable name bound to flag %q", f.Name))
	}
	f.bindings = append(f.bindings, binding{source: SourceEnv, key: name})
	return f
}

// BindConfig makes the flag take its value from get(key) when it is not given
// on the command line. It returns f; see BindEnv for how the order of the calls
// sets their precedence.
//
// A nil result means there is no value, and Parse moves on to the next
// binding. That covers every nil: a nil interface, a nil pointer, a nil slice
// and a nil map all mean the key is absent, which is what a getter backed by a
// decoder returns. A pointer that is not nil is dereferenced, so a getter may
// return a field of a decoded struct. A slice or map that is empty but not nil
// is a value, and replaces the flag's default.
//
// get is called by Parse, not by BindConfig, so the configuration it reads
// from may be loaded after the flags are defined. Parse sets every flag that
// has no BindConfig before it calls any get; see FlagSet.SetConfigLoader for
// loading the configuration from a location that such a flag holds.
//
// A getter must not call Parse or Set itself, and must not rely on another
// flag that has a config binding: the bindings of such flags are still being
// resolved when the getter runs, so it sees their defaults. Parse reports a
// getter that calls back into the flag set instead of recursing.
//
// The value may be a string, which is parsed as the flag's argument would be;
// a number, bool or other scalar, which is formatted and then parsed; a slice
// or array, whose elements become the elements of a list flag; or a map with
// string keys, whose entries become the entries of a map flag.
//
// A value that is present but is not valid for the flag is an error: Parse
// reports it rather than looking at the next binding.
//
// BindConfig panics if get is nil or key is empty, as these are programmer
// errors.
func (f *Flag) BindConfig(get func(key string) any, key string) *Flag {
	if get == nil {
		panic(fmt.Sprintf("gpflag: nil config getter bound to flag %q", f.Name))
	}
	if key == "" {
		panic(fmt.Sprintf("gpflag: empty config key bound to flag %q", f.Name))
	}
	f.bindings = append(f.bindings, binding{source: SourceConfig, key: key, get: get})
	return f
}

// Source reports where the flag's current value came from: SourceFlag for the
// command line or FlagSet.Set, SourceEnv or SourceConfig for a binding, and
// SourceDefault for a flag that still holds its default.
func (f *Flag) Source() Source {
	return f.source
}

// IsSet reports whether the flag was given a value: on the command line, with
// FlagSet.Set, or by a binding. It is false for a flag that still holds its
// default.
//
// Use it for a question such as "was this required flag provided?", which a
// value from the environment answers as well as one from the command line.
// Compare Source with SourceFlag to ask for the command line alone.
func (f *Flag) IsSet() bool {
	return f.source != SourceDefault
}

// bindingNames returns the flag's environment variables and config keys for
// help output, the one that wins first. The bindings are already in precedence
// order, so they are named in the order they were made.
func (f *Flag) bindingNames() []string {
	var names []string
	for _, b := range f.bindings {
		if b.source == SourceConfig {
			names = append(names, "config "+b.key)
			continue
		}
		names = append(names, "env "+b.key)
	}
	return names
}

func (f *Flag) hasConfigBinding() bool {
	return slices.ContainsFunc(f.bindings, func(b binding) bool { return b.source == SourceConfig })
}

// SetConfigLoader sets a function that Parse calls to load the configuration
// that the getters of BindConfig read from. It is for a program whose config
// location is itself a flag:
//
//	fs.NewVar(&configFile, "config", "app.yaml", "config file").BindEnv("APP_CONFIG")
//	fs.NewVar(&listen, "listen", ":8090", "address").BindConfig(config.Get, "server.listen")
//
//	fs.SetConfigLoader(func() error {
//		return config.Load(file.Provider(configFile), yaml.Parser())
//	})
//
// Parse calls load once, after the command line and after every flag that has
// no BindConfig has its value, and before it calls any getter. So load sees
// --config whether it came from the command line, from $APP_CONFIG or from its
// default. It does not see a flag that has a BindConfig of its own: those
// still hold their defaults.
//
// An error from load is returned by Parse, wrapped in a *ConfigLoadError, and
// no getter is called. load is not called at all when Parse already failed:
// on the command line, or on an invalid value for one of the flags that load
// can see.
//
// Like a getter, load must not call Parse or Set.
func (f *FlagSet) SetConfigLoader(load func() error) {
	f.loadConfig = load
}

// errResolving is returned when a config loader or getter calls back into the
// flag set. Both run inside Parse, so one that parses or sets flags has no
// defined result and would recurse without end.
var errResolving = errors.New("gpflag: Parse or Set called from a config loader or getter")

// resolveBindings gives every flag that was not set on the command line the
// value of the first binding made for it that has one. It reports every
// invalid value, not only the first.
//
// Flags without a config binding are resolved first. The config loader runs
// next, so that it and the getters can rely on a flag that says where the
// configuration is, and the flags with a config binding come last.
func (f *FlagSet) resolveBindings() error {
	f.resolving = true
	defer func() { f.resolving = false }()

	err := f.resolvePass(false)
	if f.loadConfig != nil {
		// The loader relies on the flags of the first pass, and the getters
		// rely on the loader.
		if err != nil {
			return err
		}
		if err := f.loadConfig(); err != nil {
			return &ConfigLoadError{cause: err}
		}
	}
	return errors.Join(err, f.resolvePass(true))
}

// resolvePass resolves the flags that have a config binding, or those that
// have none.
func (f *FlagSet) resolvePass(withConfig bool) error {
	var errs []error
	for _, flag := range f.orderedFormal {
		if flag.source == SourceFlag || len(flag.bindings) == 0 || flag.hasConfigBinding() != withConfig {
			continue
		}
		if err := flag.resolve(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// resolve sets the flag from the first binding made for it that has a value.
func (f *Flag) resolve() error {
	for _, b := range f.bindings {
		var value any
		var ok bool
		switch b.source {
		case SourceEnv:
			if value, ok = os.LookupEnv(b.key); !ok {
				continue
			}
		case SourceConfig:
			if value, ok = deref(b.get(b.key)); !ok {
				continue
			}
		}

		if err := f.setBound(value); err != nil {
			return &InvalidBoundValueError{flag: f, source: b.source, key: b.key, value: value, cause: err}
		}
		f.source = b.source
		return nil
	}
	return nil
}

// deref returns a config getter's result with pointers followed, and reports
// false when the result is no value at all: a nil interface, a nil pointer, a
// nil slice or a nil map. A slice or map that is empty but not nil is a value,
// and replaces the flag's default.
func deref(value any) (any, bool) {
	for {
		v := reflect.ValueOf(value)
		if !v.IsValid() {
			return nil, false
		}
		switch v.Kind() {
		case reflect.Pointer:
			if v.IsNil() {
				return nil, false
			}
			value = v.Elem().Interface()
		case reflect.Slice, reflect.Map:
			return value, !v.IsNil()
		default:
			return value, true
		}
	}
}

// setBound stores a bound value in the flag. The caller records the binding
// as the flag's source. Like the flag's first
// occurrence on the command line, it replaces a default list or map.
func (f *Flag) setBound(value any) error {
	if text, ok := codec.Text(value); ok {
		return f.setFirst(text)
	}

	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Slice, reflect.Array:
		fields := make([]string, v.Len())
		for i := range fields {
			text, ok := codec.Text(v.Index(i).Interface())
			if !ok {
				return fmt.Errorf("unsupported list element of type %T", v.Index(i).Interface())
			}
			fields[i] = text
		}
		// A list value takes the elements as they are, with no CSV splitting.
		if list, ok := f.Value.(SliceValue); ok {
			return list.Replace(fields)
		}
		return f.setFirst(csv.Format(fields))

	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String {
			return fmt.Errorf("unsupported map with keys of type %s", v.Type().Key())
		}
		pairs := make([]string, 0, v.Len())
		for iter := v.MapRange(); iter.Next(); {
			text, ok := codec.Text(iter.Value().Interface())
			if !ok {
				return fmt.Errorf("unsupported map value of type %T", iter.Value().Interface())
			}
			pairs = append(pairs, iter.Key().String()+"="+text)
		}
		slices.Sort(pairs)
		return f.setFirst(csv.Format(pairs))
	}

	return fmt.Errorf("unsupported value of type %T", value)
}

// setFirst parses text into the flag as its first occurrence.
func (f *Flag) setFirst(text string) error {
	if setter, ok := f.Value.(FirstSetter); ok {
		return setter.SetFirst(text, true)
	}
	return f.Value.Set(text)
}
