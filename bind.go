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
	source     Source
	key        string
	get        func(key string) any // SourceConfig only
	allowEmpty bool                 // SourceEnv only
}

// BindEnv makes the flag take its value from the named environment variables
// when it is not given on the command line. It returns f, so that calls chain:
//
//	fs.NewVar(&listen, "listen", ":8090", "address to listen on").
//		BindEnv("APP_LISTEN").
//		BindConfig(config.Get, "server.listen")
//
// The binding made last wins. Parse tries a flag's bindings from the last one
// made to the first and uses the first of those that has a value, so the flag
// above prefers the config to the environment. The same goes for the names of
// one BindEnv call: the last name that is set wins. The command line always
// comes before every binding.
//
// An environment variable that is set to the empty string counts as not set,
// and Parse moves on to the next binding. That diverges from the command line
// on purpose: an empty entry on the command line is an explicit act, while an
// empty environment variable usually is not, and Compose, Kubernetes and CI
// matrices produce one whenever a variable is unset by being passed empty. A
// string flag keeps its default instead of taking "", a list or map keeps its
// default instead of losing it, and a bool or a number does not fail to parse.
// Use BindEnvAllowEmpty for the command line behavior.
//
// A value that is present but is not valid for the flag is an error: Parse
// reports it rather than looking at the next binding.
//
// The text is parsed as the flag's argument would be. Help output lists the
// variables after the flag's usage.
//
// BindEnv panics if a name is empty, as this is a programmer error.
func (f *Flag) BindEnv(names ...string) *Flag {
	return f.bindEnv(names, false)
}

// BindEnvAllowEmpty is BindEnv, except that an environment variable set to the
// empty string is a value, as an empty argument on the command line is: it sets
// a string flag to "", replaces a list or map with an empty one, and fails to
// parse for a bool or a number. Use it when the deployment needs to clear a
// value that has a non-empty default.
//
//	fs.NewVar(&tags, "tag", []string{"default"}, "tags").
//		BindEnvAllowEmpty("APP_TAGS")
//
// BindEnvAllowEmpty panics if a name is empty, as this is a programmer error.
func (f *Flag) BindEnvAllowEmpty(names ...string) *Flag {
	return f.bindEnv(names, true)
}

func (f *Flag) bindEnv(names []string, allowEmpty bool) *Flag {
	for _, name := range names {
		if name == "" {
			panic(fmt.Sprintf("gpflag: empty environment variable name bound to flag %q", f.Name))
		}
		f.bindings = append(f.bindings, binding{source: SourceEnv, key: name, allowEmpty: allowEmpty})
	}
	return f
}

// BindConfig makes the flag take its value from get(key) when it is not given
// on the command line. It returns f; see BindEnv for how the order of bindings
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
// has no BindConfig before it calls any get, so a get may load its
// configuration on first use from a flag that holds the file's location.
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

// Source reports where the flag's current value came from.
func (f *Flag) Source() Source {
	if f.Changed {
		return SourceFlag
	}
	return f.source
}

// bindingNames returns the flag's environment variables and config keys for
// help output, the one that wins first: the binding made last wins, so it is
// named before the ones it takes precedence over.
func (f *Flag) bindingNames() []string {
	var names []string
	for _, b := range slices.Backward(f.bindings) {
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

// errGetterCallback is returned when a config getter calls back into the flag
// set. Bindings are resolved inside Parse, so a getter that parses or sets
// flags has no defined result and would recurse without end.
var errGetterCallback = errors.New("gpflag: Parse or Set called from a config getter")

// resolveBindings gives every flag that was not set on the command line the
// value of the last binding made for it that has one. It reports every
// invalid value, not only the first.
//
// Flags without a config binding are resolved first, so that a config getter
// can rely on a flag that says where the configuration is.
func (f *FlagSet) resolveBindings() error {
	f.resolving = true
	defer func() { f.resolving = false }()

	var errs []error
	for _, withConfig := range []bool{false, true} {
		for _, flag := range f.orderedFormal {
			if flag.Changed || len(flag.bindings) == 0 || flag.hasConfigBinding() != withConfig {
				continue
			}
			if err := flag.resolve(); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// resolve sets the flag from the last binding made for it that has a value.
func (f *Flag) resolve() error {
	for _, b := range slices.Backward(f.bindings) {
		var value any
		var ok bool
		switch b.source {
		case SourceEnv:
			var text string
			text, ok = os.LookupEnv(b.key)
			if !ok || (text == "" && !b.allowEmpty) {
				continue
			}
			value = text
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

// setBound stores a bound value in the flag without marking it Changed, so
// that Changed keeps meaning "set on the command line". Like the flag's first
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
