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

// BindEnv makes the flag take its value from the named environment variables
// when it is not given on the command line. It returns f, so that calls chain:
//
//	fs.NewVar(&listen, "listen", ":8090", "address to listen on").
//		BindEnv("APP_LISTEN").
//		BindConfig(config.Get, "server.listen")
//
// Parse tries a flag's bindings in the order they were made and uses the first
// that has a value, so the order of the BindEnv and BindConfig calls is the
// order of precedence. The command line always comes first.
//
// A variable counts as having a value when it is set, even to the empty
// string. The text is parsed as the flag's argument would be. Help output
// lists the variables after the flag's usage.
//
// BindEnv panics if a name is empty, as this is a programmer error.
func (f *Flag) BindEnv(names ...string) *Flag {
	for _, name := range names {
		if name == "" {
			panic(fmt.Sprintf("gpflag: empty environment variable name bound to flag %q", f.Name))
		}
		f.bindings = append(f.bindings, binding{source: SourceEnv, key: name})
	}
	return f
}

// BindConfig makes the flag take its value from get(key) when it is not given
// on the command line. A nil result means there is no value. It returns f; see
// BindEnv for how the order of bindings sets their precedence.
//
// get is called by Parse, not by BindConfig, so the configuration it reads
// from may be loaded after the flags are defined. Parse sets every flag that
// has no BindConfig before it calls any get, so a get may load its
// configuration on first use from a flag that holds the file's location.
//
// The value may be a string, which is parsed as the flag's argument would be;
// a number, bool or other scalar, which is formatted and then parsed; a slice
// or array, whose elements become the elements of a list flag; or a map with
// string keys, whose entries become the entries of a map flag.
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

// envNames returns the environment variables bound to the flag, in order.
func (f *Flag) envNames() []string {
	var names []string
	for _, b := range f.bindings {
		if b.source == SourceEnv {
			names = append(names, b.key)
		}
	}
	return names
}

func (f *Flag) hasConfigBinding() bool {
	return slices.ContainsFunc(f.bindings, func(b binding) bool { return b.source == SourceConfig })
}

// SetLookupEnv replaces the function that looks up the environment variables
// bound with BindEnv, which is os.LookupEnv by default. Tests use it to supply
// an environment without changing the process's own.
func (f *FlagSet) SetLookupEnv(lookup func(name string) (value string, ok bool)) {
	f.lookupEnv = lookup
}

// resolveBindings gives every flag that was not set on the command line the
// value of its first binding that has one. It reports every invalid value,
// not only the first.
//
// Flags without a config binding are resolved first, so that a config getter
// can rely on a flag that says where the configuration is.
func (f *FlagSet) resolveBindings() error {
	lookupEnv := f.lookupEnv
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}

	var errs []error
	for _, withConfig := range []bool{false, true} {
		for _, flag := range f.orderedFormal {
			if flag.Changed || len(flag.bindings) == 0 || flag.hasConfigBinding() != withConfig {
				continue
			}
			if err := flag.resolve(lookupEnv); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// resolve sets the flag from its first binding that has a value.
func (f *Flag) resolve(lookupEnv func(string) (string, bool)) error {
	for _, b := range f.bindings {
		var value any
		switch b.source {
		case SourceEnv:
			text, ok := lookupEnv(b.key)
			if !ok {
				continue
			}
			value = text
		case SourceConfig:
			if value = b.get(b.key); value == nil {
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
