// Copyright 2026 The naja-go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package gpflag_test

import (
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	flag "github.com/naja-go/gpflag"
	"github.com/naja-go/gpflag/pkg/types"
)

// newBindSet returns a FlagSet for a test whose environment holds env. The
// variables are those of the process, set for as long as the test runs.
func newBindSet(t *testing.T, env map[string]string) *flag.FlagSet {
	t.Helper()
	for name, value := range env {
		t.Setenv(name, value)
	}
	return flag.NewFlagSet("bind", flag.ContinueOnError)
}

// mapGetter returns a config getter backed by a map; missing keys are nil.
func mapGetter(config map[string]any) func(string) any {
	return func(key string) any { return config[key] }
}

func TestBindPrecedence(t *testing.T) {
	tests := map[string]struct {
		args       []string
		env        map[string]string
		config     map[string]any
		configLast bool
		want       string
		source     flag.Source
	}{
		"default":                         {want: ":8090", source: flag.SourceDefault},
		"config":                          {config: map[string]any{"listen": ":1"}, want: ":1", source: flag.SourceConfig},
		"env":                             {env: map[string]string{"GPTEST_LISTEN": ":2"}, want: ":2", source: flag.SourceEnv},
		"env bound first wins":            {env: map[string]string{"GPTEST_LISTEN": ":2"}, config: map[string]any{"listen": ":1"}, want: ":2", source: flag.SourceEnv},
		"config bound first wins":         {env: map[string]string{"GPTEST_LISTEN": ":2"}, config: map[string]any{"listen": ":1"}, configLast: true, want: ":1", source: flag.SourceConfig},
		"command line wins":               {args: []string{"--listen", ":3"}, env: map[string]string{"GPTEST_LISTEN": ":2"}, config: map[string]any{"listen": ":1"}, want: ":3", source: flag.SourceFlag},
		"command line wins, config first": {args: []string{"--listen", ":3"}, env: map[string]string{"GPTEST_LISTEN": ":2"}, config: map[string]any{"listen": ":1"}, configLast: true, want: ":3", source: flag.SourceFlag},
		"empty env is a value":            {env: map[string]string{"GPTEST_LISTEN": ""}, config: map[string]any{"listen": ":1"}, want: "", source: flag.SourceEnv},
		"empty env beats the default":     {env: map[string]string{"GPTEST_LISTEN": ""}, want: "", source: flag.SourceEnv},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			fs := newBindSet(t, tt.env)
			var listen string
			f := fs.NewVar(&listen, "listen", ":8090", "address to listen on")
			if tt.configLast {
				f.BindConfig(mapGetter(tt.config), "listen").BindEnv("GPTEST_LISTEN")
			} else {
				f.BindEnv("GPTEST_LISTEN").BindConfig(mapGetter(tt.config), "listen")
			}

			if err := fs.Parse(tt.args); err != nil {
				t.Fatal(err)
			}
			if listen != tt.want {
				t.Errorf("got %q, want %q", listen, tt.want)
			}
			if got := f.Source(); got != tt.source {
				t.Errorf("got source %v, want %v", got, tt.source)
			}
			if wantSet := tt.source != flag.SourceDefault; f.IsSet() != wantSet || fs.IsSet("listen") != wantSet {
				t.Errorf("got IsSet %v and %v, want %v", f.IsSet(), fs.IsSet("listen"), wantSet)
			}
			if got := fs.Source("listen"); got != tt.source {
				t.Errorf("got FlagSet.Source %v, want %v", got, tt.source)
			}
		})
	}
}

// precedenceCase is one row of the first-bound-wins matrix: what the two bound
// environment variables hold, what the config getter holds, what the command
// line says, and the value and source that must come out of it.
type precedenceCase[T any] struct {
	env1, env2  string // "" leaves the variable unset
	config      any
	args        []string
	configFirst bool // bind the config before the environment chain
	want        T
	source      flag.Source
}

// checkPrecedence runs the matrix for one flag type. Every row binds the first
// environment variable, the second, and a config key in that order, or the
// config key first; the flag's default is the value that survives none of them.
func checkPrecedence[T any](t *testing.T, def T, cases map[string]precedenceCase[T]) {
	t.Helper()
	for name, tt := range cases {
		t.Run(name, func(t *testing.T) {
			env := map[string]string{}
			if tt.env1 != "" {
				env["GPTEST_FIRST"] = tt.env1
			}
			if tt.env2 != "" {
				env["GPTEST_SECOND"] = tt.env2
			}
			fs := newBindSet(t, env)
			var got T
			f := fs.NewVar(&got, "value", def, "a value")
			if tt.configFirst {
				f.BindConfig(mapGetter(map[string]any{"value": tt.config}), "value")
				f.BindEnv("GPTEST_FIRST").BindEnv("GPTEST_SECOND")
			} else {
				f.BindEnv("GPTEST_FIRST").BindEnv("GPTEST_SECOND").BindConfig(mapGetter(map[string]any{"value": tt.config}), "value")
			}

			if err := fs.Parse(tt.args); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %#v, want %#v", got, tt.want)
			}
			if f.Source() != tt.source {
				t.Errorf("got source %v, want %v", f.Source(), tt.source)
			}
		})
	}
}

// TestBindFirstBoundWins pins the chain across the command line, two
// environment variables, a config key and the default, for every kind of flag.
func TestBindFirstBoundWins(t *testing.T) {
	t.Run("bool", func(t *testing.T) {
		checkPrecedence(t, true, map[string]precedenceCase[bool]{
			"default":                  {want: true, source: flag.SourceDefault},
			"first env":                {env1: "false", env2: "true", config: true, want: false, source: flag.SourceEnv},
			"first env, config first":  {env1: "false", env2: "true", config: true, configFirst: true, want: true, source: flag.SourceConfig},
			"second env":               {env2: "true", config: false, want: true, source: flag.SourceEnv},
			"second env, config first": {env2: "true", config: false, configFirst: true, want: false, source: flag.SourceConfig},
			"command line":             {args: []string{"--value=false"}, env1: "false", env2: "true", config: true, want: false, source: flag.SourceFlag},
		})
	})

	t.Run("int", func(t *testing.T) {
		checkPrecedence(t, 10, map[string]precedenceCase[int]{
			"default":                  {want: 10, source: flag.SourceDefault},
			"first env":                {env1: "11", env2: "12", config: 13, want: 11, source: flag.SourceEnv},
			"first env, config first":  {env1: "11", env2: "12", config: 13, configFirst: true, want: 13, source: flag.SourceConfig},
			"second env":               {env2: "12", config: 13, want: 12, source: flag.SourceEnv},
			"second env, config first": {env2: "12", config: 13, configFirst: true, want: 13, source: flag.SourceConfig},
			"config":                   {config: 13, want: 13, source: flag.SourceConfig},
			"command line":             {args: []string{"--value=14"}, env1: "11", env2: "12", config: 13, want: 14, source: flag.SourceFlag},
		})
	})

	t.Run("string", func(t *testing.T) {
		checkPrecedence(t, "default", map[string]precedenceCase[string]{
			"default":                  {want: "default", source: flag.SourceDefault},
			"first env":                {env1: "first", env2: "second", config: "config", want: "first", source: flag.SourceEnv},
			"first env, config first":  {env1: "first", env2: "second", config: "config", configFirst: true, want: "config", source: flag.SourceConfig},
			"second env":               {env2: "second", config: "config", want: "second", source: flag.SourceEnv},
			"second env, config first": {env2: "second", config: "config", configFirst: true, want: "config", source: flag.SourceConfig},
			"config":                   {config: "config", want: "config", source: flag.SourceConfig},
			"command line":             {args: []string{"--value=argv"}, env1: "first", env2: "second", config: "config", want: "argv", source: flag.SourceFlag},
		})
	})

	t.Run("string slice", func(t *testing.T) {
		checkPrecedence(t, []string{"default"}, map[string]precedenceCase[[]string]{
			"default":                  {want: []string{"default"}, source: flag.SourceDefault},
			"first env":                {env1: "first", env2: "second", config: []any{"config"}, want: []string{"first"}, source: flag.SourceEnv},
			"first env, config first":  {env1: "first", env2: "second", config: []any{"config"}, configFirst: true, want: []string{"config"}, source: flag.SourceConfig},
			"second env":               {env2: "second", config: []any{"config"}, want: []string{"second"}, source: flag.SourceEnv},
			"second env, config first": {env2: "second", config: []any{"config"}, configFirst: true, want: []string{"config"}, source: flag.SourceConfig},
			"config":                   {config: []any{"config"}, want: []string{"config"}, source: flag.SourceConfig},
			"command line":             {args: []string{"--value=argv"}, env1: "first", env2: "second", config: []any{"config"}, want: []string{"argv"}, source: flag.SourceFlag},
		})
	})

	t.Run("int slice", func(t *testing.T) {
		checkPrecedence(t, []int{10}, map[string]precedenceCase[[]int]{
			"default":                  {want: []int{10}, source: flag.SourceDefault},
			"first env":                {env1: "11", env2: "12", config: []any{13}, want: []int{11}, source: flag.SourceEnv},
			"first env, config first":  {env1: "11", env2: "12", config: []any{13}, configFirst: true, want: []int{13}, source: flag.SourceConfig},
			"second env":               {env2: "12", config: []any{13}, want: []int{12}, source: flag.SourceEnv},
			"second env, config first": {env2: "12", config: []any{13}, configFirst: true, want: []int{13}, source: flag.SourceConfig},
			"config":                   {config: []any{13}, want: []int{13}, source: flag.SourceConfig},
			"command line":             {args: []string{"--value=14"}, env1: "11", env2: "12", config: []any{13}, want: []int{14}, source: flag.SourceFlag},
		})
	})

	t.Run("map", func(t *testing.T) {
		checkPrecedence(t, map[string]int{"default": 1}, map[string]precedenceCase[map[string]int]{
			"default":                  {want: map[string]int{"default": 1}, source: flag.SourceDefault},
			"first env":                {env1: "first=2", env2: "second=3", config: map[string]any{"config": 4}, want: map[string]int{"first": 2}, source: flag.SourceEnv},
			"first env, config first":  {env1: "first=2", env2: "second=3", config: map[string]any{"config": 4}, configFirst: true, want: map[string]int{"config": 4}, source: flag.SourceConfig},
			"second env":               {env2: "second=3", config: map[string]any{"config": 4}, want: map[string]int{"second": 3}, source: flag.SourceEnv},
			"second env, config first": {env2: "second=3", config: map[string]any{"config": 4}, configFirst: true, want: map[string]int{"config": 4}, source: flag.SourceConfig},
			"config":                   {config: map[string]any{"config": 4}, want: map[string]int{"config": 4}, source: flag.SourceConfig},
			"command line":             {args: []string{"--value=argv=5"}, env1: "first=2", env2: "second=3", config: map[string]any{"config": 4}, want: map[string]int{"argv": 5}, source: flag.SourceFlag},
		})
	})
}

// BindEnv binds one variable per call, and the calls are the precedence: the
// first name bound that is set wins.
func TestBindEnvBindsOneVariablePerCall(t *testing.T) {
	fs := newBindSet(t, map[string]string{"GPTEST_NEW_PORT": "2", "GPTEST_OLD_PORT": "1"})
	port := new(int)
	fs.NewVar(port, "port", 8080, "listen port").
		BindEnv("GPTEST_OLD_PORT").
		BindEnv("GPTEST_NEW_PORT").
		BindEnv("GPTEST_MISSING_PORT")

	if err := fs.Parse(nil); err != nil {
		t.Fatal(err)
	}
	if *port != 1 {
		t.Errorf("got %d, want 1", *port)
	}
}

func TestBindEnvUsesProcessEnvironmentByDefault(t *testing.T) {
	t.Setenv("GPFLAG_TEST_PORT", "9090")
	fs := flag.NewFlagSet("bind", flag.ContinueOnError)
	var port int
	fs.NewVar(&port, "port", 8080, "listen port").BindEnv("GPFLAG_TEST_PORT")

	if err := fs.Parse([]string{"arg"}); err != nil {
		t.Fatal(err)
	}
	if port != 9090 {
		t.Errorf("got %d, want 9090", port)
	}
}

func TestBindEnvParsesLikeAnArgument(t *testing.T) {
	fs := newBindSet(t, map[string]string{
		"GPTEST_TAGS":    `a,"b,c"`,
		"GPTEST_ARRAY":   "x,y",
		"GPTEST_VERBOSE": "true",
		"GPTEST_LIMITS":  "cpu=2,mem=4",
		"GPTEST_TIMEOUT": "90s",
	})
	var (
		tags    []string
		array   types.StringArray
		verbose bool
		limits  map[string]int
		timeout time.Duration
	)
	fs.NewVar(&tags, "tag", []string{"default"}, "tags").BindEnv("GPTEST_TAGS")
	fs.NewVar(&array, "array", types.StringArray{"default"}, "array").BindEnv("GPTEST_ARRAY")
	fs.NewVar(&verbose, "verbose", false, "verbose").BindEnv("GPTEST_VERBOSE")
	fs.NewVar(&limits, "limit", map[string]int{"disk": 1}, "limits").BindEnv("GPTEST_LIMITS")
	fs.NewVar(&timeout, "timeout", time.Second, "timeout").BindEnv("GPTEST_TIMEOUT")

	if err := fs.Parse(nil); err != nil {
		t.Fatal(err)
	}
	if want := []string{"a", "b,c"}; !reflect.DeepEqual(tags, want) {
		t.Errorf("tags: got %q, want %q", tags, want)
	}
	if want := (types.StringArray{"x,y"}); !reflect.DeepEqual(array, want) {
		t.Errorf("array: got %q, want %q", array, want)
	}
	if !verbose {
		t.Error("verbose: got false, want true")
	}
	if want := map[string]int{"cpu": 2, "mem": 4}; !reflect.DeepEqual(limits, want) {
		t.Errorf("limits: got %v, want %v", limits, want)
	}
	if timeout != 90*time.Second {
		t.Errorf("timeout: got %v, want 1m30s", timeout)
	}
}

// An environment variable set to the empty string is a value, exactly as an
// empty argument is on the command line, and is parsed the same way.
func TestBindEnvEmptyIsAParsedValue(t *testing.T) {
	fs := newBindSet(t, map[string]string{
		"GPTEST_VERBOSE": "",
		"GPTEST_PORT":    "",
		"GPTEST_LISTEN":  "",
		"GPTEST_TAGS":    "",
		"GPTEST_PORTS":   "",
		"GPTEST_LIMITS":  "",
	})
	var (
		verbose bool
		port    int
		listen  string
		tags    []string
		ports   []int
		limits  map[string]int
	)
	flags := map[string]*flag.Flag{
		"verbose": fs.NewVar(&verbose, "verbose", true, "").BindEnv("GPTEST_VERBOSE"),
		"port":    fs.NewVar(&port, "port", 7, "").BindEnv("GPTEST_PORT"),
		"listen":  fs.NewVar(&listen, "listen", "def", "").BindEnv("GPTEST_LISTEN"),
		"tag":     fs.NewVar(&tags, "tag", []string{"d"}, "").BindEnv("GPTEST_TAGS"),
		"ports":   fs.NewVar(&ports, "ports", []int{9}, "").BindEnv("GPTEST_PORTS"),
		"limit":   fs.NewVar(&limits, "limit", map[string]int{"a": 1}, "").BindEnv("GPTEST_LIMITS"),
	}

	err := fs.Parse(nil)
	if err == nil {
		t.Fatal("expected the bool and int flags to report an error")
	}
	for _, want := range []string{
		`invalid value "" for "--verbose" flag from environment variable GPTEST_VERBOSE: must be true or false`,
		`invalid value "" for "--port" flag from environment variable GPTEST_PORT: must be an integer`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not contain %q:\n%v", want, err)
		}
	}

	// A value that does not parse leaves the default in place; one that does
	// parse replaces it, and an empty list or map value clears it.
	if !verbose || port != 7 {
		t.Errorf("an invalid empty value changed a default: verbose=%v port=%d", verbose, port)
	}
	if listen != "" || len(tags) != 0 || len(ports) != 0 || len(limits) != 0 {
		t.Errorf("got listen=%q tags=%v ports=%v limits=%v, want empty values", listen, tags, ports, limits)
	}
	for _, name := range []string{"listen", "tag", "ports", "limit"} {
		if got := flags[name].Source(); got != flag.SourceEnv {
			t.Errorf("%s: got source %v, want %v", name, got, flag.SourceEnv)
		}
	}
}

// compareEmpty reads the same empty value from the environment and from the
// command line: the two must come out the same, error or not.
func compareEmpty[T any](t *testing.T, name string, newVar func(fs *flag.FlagSet, dst *T) *flag.Flag, arg string) {
	t.Run(name, func(t *testing.T) {
		envSet := newBindSet(t, map[string]string{"GPTEST_EMPTY": ""})
		var fromEnv T
		newVar(envSet, &fromEnv).BindEnv("GPTEST_EMPTY")
		envErr := envSet.Parse(nil)

		argvSet := flag.NewFlagSet("bind", flag.ContinueOnError)
		var fromArg T
		newVar(argvSet, &fromArg)
		argvErr := argvSet.Parse([]string{arg})

		if (envErr == nil) != (argvErr == nil) {
			t.Fatalf("environment error %v, command line error %v", envErr, argvErr)
		}
		if !reflect.DeepEqual(fromEnv, fromArg) {
			t.Errorf("environment gave %#v, command line gave %#v", fromEnv, fromArg)
		}
	})
}

// An empty environment variable is parsed as an empty argument is.
func TestBindEnvEmptyMatchesAnEmptyArgument(t *testing.T) {
	compareEmpty(t, "bool", func(fs *flag.FlagSet, dst *bool) *flag.Flag {
		return fs.NewVar(dst, "value", true, "")
	}, "--value=")
	compareEmpty(t, "int", func(fs *flag.FlagSet, dst *int) *flag.Flag {
		return fs.NewVar(dst, "value", 7, "")
	}, "--value=")
	compareEmpty(t, "string", func(fs *flag.FlagSet, dst *string) *flag.Flag {
		return fs.NewVar(dst, "value", "def", "")
	}, "--value=")
	compareEmpty(t, "string slice", func(fs *flag.FlagSet, dst *[]string) *flag.Flag {
		return fs.NewVar(dst, "value", []string{"d"}, "")
	}, "--value=")
	compareEmpty(t, "int slice", func(fs *flag.FlagSet, dst *[]int) *flag.Flag {
		return fs.NewVar(dst, "value", []int{9}, "")
	}, "--value=")
	compareEmpty(t, "map", func(fs *flag.FlagSet, dst *map[string]int) *flag.Flag {
		return fs.NewVar(dst, "value", map[string]int{"a": 1}, "")
	}, "--value=")
}

func TestBindConfigTypedValues(t *testing.T) {
	// The values are of the types that config decoders produce.
	get := mapGetter(map[string]any{
		"port":      float64(1000000), // encoding/json numbers
		"workers":   int64(4),
		"ratio":     0.25,
		"verbose":   true,
		"timeout":   90 * time.Second,
		"since":     time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		"tags":      []any{"a", "b,c"},
		"ports":     []any{float64(80), float64(443)},
		"array":     []string{"x,y", "z"},
		"csv":       "a,b",
		"limits":    map[string]any{"cpu": float64(2), "mem": 4},
		"labels":    map[string]string{"tier": "a,b", "env": "x=y"},
		"one-label": map[string]any{"tier": "a,b"},
	})
	fs := newBindSet(t, nil)
	var (
		port     int
		workers  uint8
		ratio    float64
		verbose  bool
		timeout  time.Duration
		since    time.Time
		tags     []string
		ports    []uint16
		array    types.StringArray
		csv      []string
		limits   map[string]int
		labels   map[string]string
		oneLabel map[string]string
	)
	fs.NewVar(&port, "port", 8080, "").BindConfig(get, "port")
	fs.NewVar(&workers, "workers", uint8(1), "").BindConfig(get, "workers")
	fs.NewVar(&ratio, "ratio", 1.0, "").BindConfig(get, "ratio")
	fs.NewVar(&verbose, "verbose", false, "").BindConfig(get, "verbose")
	fs.NewVar(&timeout, "timeout", time.Second, "").BindConfig(get, "timeout")
	fs.NewVar(&since, "since", time.Time{}, "").BindConfig(get, "since")
	fs.NewVar(&tags, "tag", []string{"default"}, "").BindConfig(get, "tags")
	fs.NewVar(&ports, "ports", []uint16{8080}, "").BindConfig(get, "ports")
	fs.NewVar(&array, "array", types.StringArray{"default"}, "").BindConfig(get, "array")
	fs.NewVar(&csv, "csv", nil, "").BindConfig(get, "csv")
	fs.NewVar(&limits, "limit", map[string]int{"disk": 1}, "").BindConfig(get, "limits")
	fs.NewVar(&labels, "label", nil, "").BindConfig(get, "labels")
	fs.NewVar(&oneLabel, "one-label", nil, "").BindConfig(get, "one-label")

	if err := fs.Parse(nil); err != nil {
		t.Fatal(err)
	}

	check := func(name string, got, want any) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %#v, want %#v", name, got, want)
		}
	}
	check("port", port, 1000000)
	check("workers", workers, uint8(4))
	check("ratio", ratio, 0.25)
	check("verbose", verbose, true)
	check("timeout", timeout, 90*time.Second)
	check("since", since, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	check("tags", tags, []string{"a", "b,c"})
	check("ports", ports, []uint16{80, 443})
	check("array", array, types.StringArray{"x,y", "z"})
	check("csv", csv, []string{"a", "b"})
	check("limits", limits, map[string]int{"cpu": 2, "mem": 4})
	check("labels", labels, map[string]string{"tier": "a,b", "env": "x=y"})
	check("one-label", oneLabel, map[string]string{"tier": "a,b"})
}

func TestBindConfigNilMeansNoValue(t *testing.T) {
	fs := newBindSet(t, nil)
	var port int
	f := fs.NewVar(&port, "port", 8080, "").BindConfig(mapGetter(nil), "port")

	if err := fs.Parse(nil); err != nil {
		t.Fatal(err)
	}
	if port != 8080 || f.Source() != flag.SourceDefault {
		t.Errorf("got %d from %v, want the default 8080", port, f.Source())
	}
}

// A getter's typed nil is a nil: no default is cleared and no error names a
// type the flag cannot take.
func TestBindConfigNilIsNoValue(t *testing.T) {
	nils := map[string]any{
		"nil interface":          nil,
		"typed nil slice":        []string(nil),
		"typed nil any slice":    []any(nil),
		"typed nil map":          map[string]int(nil),
		"nil pointer":            (*int)(nil),
		"nil pointer to pointer": (**int)(nil),
		"nil pointer to slice":   (*[]string)(nil),
	}
	for name, nilValue := range nils {
		t.Run(name, func(t *testing.T) {
			fs := newBindSet(t, map[string]string{"GPTEST_AFTER": "5"})
			get := func(string) any { return nilValue }
			var (
				port   int
				tags   []string
				limits map[string]int
				after  int
			)
			portFlag := fs.NewVar(&port, "port", 8080, "").BindConfig(get, "port")
			fs.NewVar(&tags, "tag", []string{"d"}, "").BindConfig(get, "tag")
			fs.NewVar(&limits, "limit", map[string]int{"a": 1}, "").BindConfig(get, "limit")
			// A nil value falls through to the binding bound after it.
			fs.NewVar(&after, "after", 1, "").BindConfig(get, "after").BindEnv("GPTEST_AFTER")

			if err := fs.Parse(nil); err != nil {
				t.Fatalf("a nil value is not an error: %v", err)
			}
			if port != 8080 || portFlag.Source() != flag.SourceDefault {
				t.Errorf("port: got %d from %v, want the default 8080", port, portFlag.Source())
			}
			if want := []string{"d"}; !reflect.DeepEqual(tags, want) {
				t.Errorf("tag: got %#v, want %#v", tags, want)
			}
			if want := map[string]int{"a": 1}; !reflect.DeepEqual(limits, want) {
				t.Errorf("limit: got %#v, want %#v", limits, want)
			}
			if after != 5 {
				t.Errorf("after: got %d, want 5 from the environment", after)
			}
		})
	}
}

// A pointer that is not nil is dereferenced; a value that is empty but not nil
// is a value and replaces the default.
func TestBindConfigDereferencesPointers(t *testing.T) {
	number := 42
	twice := &number
	tags := []string{"x", "y"}
	empty := []any{}
	fs := newBindSet(t, nil)
	var (
		port    int
		double  int
		list    []string
		cleared []string
	)
	get := mapGetter(map[string]any{
		"port":    &number,
		"double":  &twice,
		"tags":    &tags,
		"cleared": empty,
	})
	fs.NewVar(&port, "port", 8080, "").BindConfig(get, "port")
	fs.NewVar(&double, "double", 1, "").BindConfig(get, "double")
	fs.NewVar(&list, "tag", []string{"d"}, "").BindConfig(get, "tags")
	clearedFlag := fs.NewVar(&cleared, "cleared", []string{"d"}, "").BindConfig(get, "cleared")

	if err := fs.Parse(nil); err != nil {
		t.Fatal(err)
	}
	if port != 42 || double != 42 {
		t.Errorf("got port=%d double=%d, want 42 from the pointer and its pointer", port, double)
	}
	if want := []string{"x", "y"}; !reflect.DeepEqual(list, want) {
		t.Errorf("tag: got %#v, want %#v", list, want)
	}
	if len(cleared) != 0 || clearedFlag.Source() != flag.SourceConfig {
		t.Errorf("cleared: got %#v from %v, want an empty list from the config", cleared, clearedFlag.Source())
	}
}

// A getter may load its config on first use from a flag that says where the
// config is: flags without a config binding are resolved before any getter
// runs, whatever order the flags were defined in.
func TestBindConfigGetterSeesFlagsWithoutConfig(t *testing.T) {
	tests := map[string]struct {
		args []string
		env  map[string]string
		want string
	}{
		"location from env":          {env: map[string]string{"GPTEST_CONFIG_DIR": "/etc/app"}, want: "/etc/app"},
		"location from command line": {args: []string{"--config-dir", "/opt/app"}, want: "/opt/app"},
		"location from default":      {want: ".app"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			fs := newBindSet(t, tt.env)
			var listen, configDir, loadedFrom string
			loads := 0
			get := func(key string) any {
				if loads == 0 {
					loadedFrom = configDir
				}
				loads++
				return map[string]any{"listen": ":1"}[key]
			}
			// The flag that reads config is defined before the one it depends on.
			fs.NewVar(&listen, "listen", ":8090", "").BindConfig(get, "listen")
			fs.NewVar(&configDir, "config-dir", ".app", "").BindEnv("GPTEST_CONFIG_DIR")

			if err := fs.Parse(tt.args); err != nil {
				t.Fatal(err)
			}
			if loadedFrom != tt.want {
				t.Errorf("getter saw config dir %q, want %q", loadedFrom, tt.want)
			}
			if listen != ":1" {
				t.Errorf("got listen %q, want :1", listen)
			}
		})
	}
}

func TestBindConfigGetterNotCalledForCommandLineFlags(t *testing.T) {
	fs := newBindSet(t, map[string]string{"GPTEST_PORT": "1"})
	calls := 0
	get := func(string) any { calls++; return 2 }
	var port, workers int
	fs.NewVar(&port, "port", 8080, "").BindConfig(get, "port")
	fs.NewVar(&workers, "workers", 1, "").BindEnv("GPTEST_PORT").BindConfig(get, "workers")

	if err := fs.Parse([]string{"--port", "3"}); err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Errorf("getter called %d times, want 0", calls)
	}
}

func TestBindInvalidValuesAreAllReported(t *testing.T) {
	fs := newBindSet(t, map[string]string{"GPTEST_PORT": "nope"})
	get := mapGetter(map[string]any{
		"workers": "s3cret",
		"tags":    []any{[]any{"nested"}},
		"limits":  map[int]string{1: "a"},
		"other":   struct{}{},
	})
	var (
		port, workers int
		tags          []string
		limits        map[string]string
		other         string
	)
	portFlag := fs.NewVar(&port, "port", 8080, "").BindEnv("GPTEST_PORT")
	fs.NewVar(&workers, "workers", 1, "").BindConfig(get, "workers")
	fs.NewVar(&tags, "tag", []string{"default"}, "").BindConfig(get, "tags")
	fs.NewVar(&limits, "limit", nil, "").BindConfig(get, "limits")
	fs.NewVar(&other, "other", "", "").BindConfig(get, "other")

	err := fs.Parse(nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{
		`invalid value "nope" for "--port" flag from environment variable GPTEST_PORT: `,
		`invalid value "s3cret" for "--workers" flag from config key workers: `,
		`invalid value [[nested]] for "--tag" flag from config key tags: unsupported list element of type []interface {}`,
		`invalid value map[1:a] for "--limit" flag from config key limits: unsupported map with keys of type int`,
		`invalid value {} for "--other" flag from config key other: unsupported value of type struct {}`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not contain %q:\n%v", want, err)
		}
	}

	var bound *flag.InvalidBoundValueError
	if strings.Contains(err.Error(), "0x") {
		t.Errorf("an error carries a heap address:\n%v", err)
	}
	if !errors.As(err, &bound) {
		t.Fatalf("expected an InvalidBoundValueError, got %T", err)
	}
	if bound.GetFlag() != portFlag || bound.GetSource() != flag.SourceEnv || bound.GetKey() != "GPTEST_PORT" || bound.GetValue() != "nope" {
		t.Errorf("unexpected error details: flag=%q source=%v key=%q value=%v",
			bound.GetFlag().Name, bound.GetSource(), bound.GetKey(), bound.GetValue())
	}

	// A value that fails to parse leaves the flag at its default.
	if port != 8080 || portFlag.Source() != flag.SourceDefault || !reflect.DeepEqual(tags, []string{"default"}) {
		t.Errorf("flags changed by invalid values: port=%d source=%v tags=%v", port, portFlag.Source(), tags)
	}
}

// A config value is named in the error with its key, like an environment
// value, and GetValue returns the value itself.
func TestBindInvalidConfigValueIsNamed(t *testing.T) {
	const bad = "/run/secrets/token"
	fs := newBindSet(t, nil)
	get := mapGetter(map[string]any{"port": bad, "since": bad})
	var (
		port  int
		since time.Time
	)
	portFlag := fs.NewVar(&port, "port", 8080, "").BindConfig(get, "port")
	fs.NewVar(&since, "since", time.Time{}, "").BindConfig(get, "since")

	err := fs.Parse(nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{
		`invalid value "/run/secrets/token" for "--port" flag from config key port: `,
		`invalid value "/run/secrets/token" for "--since" flag from config key since: `,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not contain %q:\n%v", want, err)
		}
	}

	var bound *flag.InvalidBoundValueError
	if !errors.As(err, &bound) {
		t.Fatalf("expected an InvalidBoundValueError, got %T", err)
	}
	if bound.GetFlag() != portFlag || bound.GetSource() != flag.SourceConfig || bound.GetKey() != "port" || bound.GetValue() != bad {
		t.Errorf("unexpected error details: flag=%q source=%v key=%q value=%v",
			bound.GetFlag().Name, bound.GetSource(), bound.GetKey(), bound.GetValue())
	}
}

// A pointer from a getter is reported as the value it points at, never as a
// heap address.
func TestBindPointerValueIsNotAnAddress(t *testing.T) {
	fs := newBindSet(t, nil)
	bad := "abc"
	var port int
	fs.NewVar(&port, "port", 8080, "").BindConfig(mapGetter(map[string]any{"port": &bad}), "port")

	err := fs.Parse(nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	if want := `invalid value "abc" for "--port" flag from config key port: `; !strings.Contains(err.Error(), want) {
		t.Errorf("error does not contain %q:\n%v", want, err)
	}
	if strings.Contains(err.Error(), "0x") {
		t.Errorf("the error carries a heap address:\n%v", err)
	}
}

func TestBindingsNotAppliedAfterAParseError(t *testing.T) {
	fs := newBindSet(t, map[string]string{"GPTEST_PORT": "1"})
	var port int
	fs.NewVar(&port, "port", 8080, "").BindEnv("GPTEST_PORT")

	if err := fs.Parse([]string{"--unknown"}); err == nil {
		t.Fatal("expected an error")
	}
	if port != 8080 {
		t.Errorf("got %d, want the default 8080", port)
	}
}

// Help names every bound variable and config key, the one that wins first.
func TestBindInUsage(t *testing.T) {
	fs := newBindSet(t, nil)
	fs.New("plain", "", "no bindings")
	var port int
	var listen string
	fs.NewVarP(&port, "port", "p", 8080, "listen port").BindEnv("GPTEST_PORT").BindEnv("GPTEST_PORT_OLD")
	f := fs.NewVar(&listen, "listen", "", "address").BindEnv("GPTEST_LISTEN").BindConfig(mapGetter(nil), "listen")
	f.Deprecated = "use --port"

	usage := fs.FlagUsages()
	for _, want := range []string{
		"  -p, --port int        listen port (default 8080) (env GPTEST_PORT, env GPTEST_PORT_OLD)\n",
		"      --listen string   address (env GPTEST_LISTEN, config listen) (DEPRECATED: use --port)\n",
		"      --plain string    no bindings\n",
	} {
		if !strings.Contains(usage, want) {
			t.Errorf("usage does not contain %q:\n%s", want, usage)
		}
	}
}

// An invalid value in the binding that wins is an error: Parse does not fall
// through to the binding bound after it.
func TestBindInvalidWinningBindingDoesNotFallThrough(t *testing.T) {
	fs := newBindSet(t, map[string]string{"GPTEST_PORT": "5"})
	get := mapGetter(map[string]any{"port": "notanint"})
	var port int
	fs.NewVar(&port, "port", 8080, "").BindConfig(get, "port").BindEnv("GPTEST_PORT")

	err := fs.Parse(nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), `from config key port: `) {
		t.Errorf("error does not name the winning binding:\n%v", err)
	}
	if port != 8080 {
		t.Errorf("got %d, want the default 8080", port)
	}
}

// A getter runs inside Parse, so calling Parse or Set from one is reported
// instead of recursing until the stack runs out.
func TestBindConfigGetterMustNotCallBack(t *testing.T) {
	tests := map[string]func(fs *flag.FlagSet) error{
		"Parse": func(fs *flag.FlagSet) error { return fs.Parse(nil) },
		"Set":   func(fs *flag.FlagSet) error { return fs.Set("port", "1") },
	}
	for name, callBack := range tests {
		t.Run(name, func(t *testing.T) {
			fs := newBindSet(t, nil)
			var port int
			var inner error
			fs.NewVar(&port, "port", 8080, "").BindConfig(func(string) any {
				inner = callBack(fs)
				return 9000
			}, "port")

			if err := fs.Parse(nil); err != nil {
				t.Fatalf("the getter's own call should not fail the parse: %v", err)
			}
			if inner == nil || !strings.Contains(inner.Error(), "from a config loader or getter") {
				t.Errorf("got %v, want an error about a config getter", inner)
			}
			if port != 9000 {
				t.Errorf("got %d, want 9000", port)
			}
		})
	}
}

// A getter sees the default of another flag that has a config binding, because
// those are resolved after it, whatever order the flags were defined in.
func TestBindConfigGetterSeesConfigFlagDefault(t *testing.T) {
	fs := newBindSet(t, nil)
	var listen, database string
	seen := ""
	getListen := func(string) any { seen = database; return nil }
	fs.NewVar(&listen, "listen", "", "").BindConfig(getListen, "listen")
	fs.NewVar(&database, "database", "db", "").BindConfig(func(string) any { return "from-config" }, "database")

	if err := fs.Parse(nil); err != nil {
		t.Fatal(err)
	}
	if seen != "db" {
		t.Errorf("getter saw %q, want the default db", seen)
	}
	if database != "from-config" {
		t.Errorf("got database %q, want from-config", database)
	}
}

// ParseAll leaves setting the flags to its function, so it does not apply the
// bindings.
func TestParseAllLeavesBindingsUnapplied(t *testing.T) {
	fs := newBindSet(t, map[string]string{"GPTEST_PORT": "5"})
	var port int
	fs.NewVar(&port, "port", 8080, "").BindEnv("GPTEST_PORT")

	if err := fs.ParseAll(nil, func(*flag.Flag, string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if port != 8080 {
		t.Errorf("got %d, want the default 8080", port)
	}
}

func TestBindPanics(t *testing.T) {
	tests := map[string]func(f *flag.Flag){
		"empty env name":    func(f *flag.Flag) { f.BindEnv("") },
		"nil config getter": func(f *flag.Flag) { f.BindConfig(nil, "port") },
		"empty config key":  func(f *flag.Flag) { f.BindConfig(mapGetter(nil), "") },
	}
	for name, bind := range tests {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("expected a panic")
				}
			}()
			var port int
			bind(flag.NewFlagSet("bind", flag.ContinueOnError).NewVar(&port, "port", 8080, ""))
		})
	}
}

func TestSourceString(t *testing.T) {
	for source, want := range map[flag.Source]string{
		flag.SourceDefault: "default",
		flag.SourceFlag:    "flag",
		flag.SourceEnv:     "env",
		flag.SourceConfig:  "config",
		flag.Source(9):     "Undefined source(9)",
	} {
		if got := source.String(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

// The loader runs once, after the flags it may rely on and before any getter,
// wherever the config location came from.
func TestConfigLoader(t *testing.T) {
	tests := map[string]struct {
		args []string
		env  map[string]string
		want string
	}{
		"location from default":      {want: "app.yaml"},
		"location from environment":  {env: map[string]string{"GPTEST_CONFIG": "env.yaml"}, want: "env.yaml"},
		"location from command line": {args: []string{"--config", "cli.yaml"}, env: map[string]string{"GPTEST_CONFIG": "env.yaml"}, want: "cli.yaml"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			fs := newBindSet(t, tt.env)
			var (
				configFile, listen string
				config             map[string]any
				events             []string
			)
			get := func(key string) any {
				events = append(events, "get "+key)
				return config[key]
			}
			// The flags that read the config are defined before the one the
			// loader depends on.
			listenFlag := fs.NewVar(&listen, "listen", ":8090", "").BindConfig(get, "listen")
			fs.New("workers", 1, "")
			fs.Lookup("workers").BindConfig(get, "workers")
			fs.NewVar(&configFile, "config", "app.yaml", "").BindEnv("GPTEST_CONFIG")

			fs.SetConfigLoader(func() error {
				events = append(events, "load "+configFile)
				config = map[string]any{"listen": ":1"}
				return nil
			})

			if err := fs.Parse(tt.args); err != nil {
				t.Fatal(err)
			}
			if want := []string{"load " + tt.want, "get listen", "get workers"}; !reflect.DeepEqual(events, want) {
				t.Errorf("got events %q, want %q", events, want)
			}
			if listen != ":1" || listenFlag.Source() != flag.SourceConfig {
				t.Errorf("got listen %q from %v, want :1 from the config", listen, listenFlag.Source())
			}
		})
	}
}

// A loader that fails stops Parse before any getter reads the config.
func TestConfigLoaderError(t *testing.T) {
	fs := newBindSet(t, nil)
	cause := errors.New("no such file")
	var listen string
	gets := 0
	f := fs.NewVar(&listen, "listen", ":8090", "").BindConfig(func(string) any { gets++; return ":1" }, "listen")
	fs.SetConfigLoader(func() error { return cause })

	err := fs.Parse(nil)
	if _, ok := errors.AsType[*flag.ConfigLoadError](err); !ok || !errors.Is(err, cause) {
		t.Fatalf("got %v, want a ConfigLoadError that wraps the cause", err)
	}
	if got, want := err.Error(), "loading config: no such file"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if gets != 0 || listen != ":8090" || f.Source() != flag.SourceDefault {
		t.Errorf("got %d getter calls and listen %q from %v, want the default untouched", gets, listen, f.Source())
	}
}

// The loader is not called when Parse has already failed, on the command line
// or on a flag that the loader may rely on.
func TestConfigLoaderNotCalledAfterAnError(t *testing.T) {
	tests := map[string]struct {
		args []string
		env  map[string]string
	}{
		"command line error":     {args: []string{"--nope"}},
		"invalid bound location": {env: map[string]string{"GPTEST_RETRIES": "many"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			fs := newBindSet(t, tt.env)
			fs.SetOutput(io.Discard)
			loads, gets := 0, 0
			fs.New("retries", 3, "")
			fs.Lookup("retries").BindEnv("GPTEST_RETRIES")
			fs.New("listen", ":8090", "")
			fs.Lookup("listen").BindConfig(func(string) any { gets++; return nil }, "listen")
			fs.SetConfigLoader(func() error { loads++; return nil })

			if err := fs.Parse(tt.args); err == nil {
				t.Fatal("got no error")
			}
			if loads != 0 || gets != 0 {
				t.Errorf("got %d loads and %d getter calls, want none", loads, gets)
			}
		})
	}
}

// A loader, like a getter, must not call back into the flag set.
func TestConfigLoaderMustNotCallBack(t *testing.T) {
	fs := newBindSet(t, nil)
	fs.New("port", 8080, "")
	var inner error
	fs.SetConfigLoader(func() error {
		inner = fs.Set("port", "1")
		return nil
	})

	if err := fs.Parse(nil); err != nil {
		t.Fatal(err)
	}
	if inner == nil || !strings.Contains(inner.Error(), "from a config loader or getter") {
		t.Errorf("got %v, want an error about a config loader", inner)
	}
}

// ParseAll leaves the bindings unapplied, so it has no config to load.
func TestParseAllDoesNotCallTheConfigLoader(t *testing.T) {
	fs := newBindSet(t, nil)
	fs.New("port", 8080, "")
	loads := 0
	fs.SetConfigLoader(func() error { loads++; return nil })

	if err := fs.ParseAll(nil, func(*flag.Flag, string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if loads != 0 {
		t.Errorf("got %d loads, want none", loads)
	}
}

// A flag that does not exist has no source and is not set. Set counts as the
// command line.
func TestSourceAndIsSetByName(t *testing.T) {
	fs := newBindSet(t, nil)
	fs.New("port", 8080, "")

	if fs.IsSet("port") || fs.IsSet("missing") || fs.Source("missing") != flag.SourceDefault {
		t.Error("a default or missing flag reports a value")
	}
	if err := fs.Set("port", "1"); err != nil {
		t.Fatal(err)
	}
	if !fs.IsSet("port") || fs.Source("port") != flag.SourceFlag || !fs.Lookup("port").IsSet() {
		t.Errorf("got IsSet %v from %v after Set, want SourceFlag", fs.IsSet("port"), fs.Source("port"))
	}
}
