<img width="1280" height="640" alt="gpflag-banner" src="https://github.com/user-attachments/assets/d608a0c6-acda-495c-b751-7ebf011677f1" />

---

`gpflag` is a hard fork of `spf13/pflag`. It uses Go generics instead of type-specific APIs,
utilizes a modern `New(...)` syntax, provides `spf13/pflag` feature-compatible custom types,
and implements zero global state.

```sh
go get github.com/naja-go/gpflag
```

```go
package main

import (
	"fmt"
	"os"

	"github.com/naja-go/gpflag"
	"github.com/naja-go/gpflag/pkg/types"
)

func main() {
	// Define this program's flagset
	f := gpflag.NewFlagSet("server", gpflag.ContinueOnError)

	// Define some flags on the flagset
	port := f.NewP("port", "p", 8080, "listen port")
	var verbose types.Count
	f.NewVarP(&verbose, "verbose", "v", types.Count(0), "verbosity")

	// Parse flags
	if err := f.Parse(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	// go run main.go -p 1111 -vvv helloworld
	// prints: "1111 3 [woof]"
	fmt.Println(*port, verbose, f.Args())
}
```

Flags are always created on a `FlagSet`:

```go
func (f *FlagSet) New[T any](name string, value T, usage string) *T
func (f *FlagSet) NewP[T any](name, shorthand string, value T, usage string) *T
func (f *FlagSet) NewVar[T any](p *T, name string, value T, usage string) *Flag
func (f *FlagSet) NewVarP[T any](p *T, name, shorthand string, value T, usage string) *Flag
```

`New` and `NewP` return a typed pointer to the value, as `pflag`'s `Int(...)` and
`String(...)` and other typed-specific functions did.

`NewVar` and `NewVarP` bind a variable you already hold and return the non-generic
`*Flag`, which is where you set `Hidden`, `Deprecated`, `NoOptDefVal`, or can
ask `IsSet()`. `fs.Lookup(name)` returns the `*Flag` for any flag.

There is no package global flag set: unlike `pflag` and Go's `flag`, `gpflag` has no
`CommandLine` and no package-level `New`, `Parse`, `Lookup`, or `Args`.
You can create one with `NewFlagSet` and pass `os.Args[1:]` to `Parse`:

```go
var globalFlags gpflag.FlagSet

func init() {
	globalFlags = *gpflag.NewFlagSet("global-flags", gpflag.ContinueOnError)
}
```

`NewVar` initializes the supplied variable to the default.
Unsupported types and nil destination pointers panic at construction as this is
a programmer error.
Invalid arguments return errors.

When the pointer is not at hand, for example when a flag is defined in one
place and read in another, retrieve the stored value by name or from its
`*Flag`, without formatting and reparsing:

```go
value := fs.Get[int]("port")
```

`Get` panics if the flag does not exist or `T` is not its exact type, since both
are programming errors. `TryGet` has the same three forms and returns
`(T, error)` instead, for flags or types that are not known statically:

```go
value, err := fs.TryGet[int]("port")
```

Retrieval uses a Go type assertion: `Get[int]` cannot retrieve a `uint16`, nor can
it discard a named type. Bound variables and returned slices/maps have ordinary
Go storage-sharing semantics. FlagSets are not safe for concurrent mutation:
`Parse` and `Set` must not be called concurrently with each other or with a
binding's getter, because the reentrancy guard (`FlagSet.resolving`) is a plain
bool.

## Environment variables and config values

A flag can take its value from somewhere other than the command line. Call
`BindEnv` and `BindConfig` on the `*Flag` that `NewVar` and `NewVarP` return,
and parse as usual. With [ophio](https://github.com/naja-go/ophio) reading the
config file:

```go
config := ophio.New(".")
if err := config.Load(file.Provider("app.yaml"), yaml.Parser()); err != nil {
	log.Fatal(err)
}

fs := gpflag.NewFlagSet("app", gpflag.ContinueOnError)

var listen string
fs.NewVarP(&listen, "listen", "l", ":8090", "address to listen on").
	BindEnv("APP_LISTEN").
	BindEnv("APP_PORT_LISTEN").
	BindConfig(config.Get, "server.listen")

if err := fs.Parse(os.Args[1:]); err != nil {
	log.Fatal(err)
}
```

`listen` is now `--listen` if it was given, or else `$APP_LISTEN`, or else
`$APP_PORT_LISTEN`, or else `server.listen` from `app.yaml`, or else `:8090`.

### Which source wins

The command line always comes first, then the bindings **in the order they were
made**, then the flag's default. `Parse` uses the first binding of a flag that
has a value, so the flag above reads the environment before the config file.

The order of the calls **is** the precedence, top-down: nothing gives the
environment or the config file a rank of its own, so the 12-factor stack is the
natural way to write it, the environment first and the config file after it:

```go
fs.NewVar(&listen, "listen", ":8090", "address to listen on").
	BindEnv("APP_LISTEN").                    // 1. the environment
	BindConfig(config.Get, "server.listen")   // 2. the config file
```

Swap the two calls and the config file wins over the environment instead.
Binding more places extends the chain downwards, and the compiled-in default is
always last.

A binding whose value does not parse is an error. That value is not reported as
absent and the chain does not continue past it: a broken config file is not
swallowed because an environment variable was set too, nor the other way
round.

### Environment variables

`BindEnv` takes one name and is called once per variable. A variable that is
set is parsed as the flag's argument would be:

```go
fs.NewVar(&port, "port", 8080, "listen port").
	BindEnv("APP_PORT").
	BindEnv("PORT") // used when APP_PORT is not set
```

A variable that is set to the empty string **is a value**, exactly as `--port=`
is on the command line, and parses the same way. That is one rule for both
sources, and it has consequences worth knowing before a deployment finds them:

- `APP_DEBUG=` on a bool fails with `must be true or false`. A variable that is
  not set at all is what falls through to the next binding; a variable that is
  set to nothing is an argument that does not parse.
- `APP_TAGS=` on a list, or `APP_LIMITS=` on a map, **clears the default**: the
  flag ends up with an empty value rather than its compiled-in one.
- `APP_LISTEN=` on a string sets it to `""`.

This is the same trade the command line makes, and Compose, Kubernetes and CI
matrices that pass an empty variable through now say so explicitly.

Help output lists the variables and the config keys in precedence order, the
one that wins first: `(env APP_LISTEN, env APP_PORT_LISTEN, config
server.listen)`.

### Config values

`BindConfig` takes a getter and a key. `gpflag` reads no config files itself:
the getter is any `func(key string) any` that returns nil when it has no value.
ophio's `Get` method is one, and so is the `Get` of most config libraries. The
value may be a string, a number or bool, a list, or a map with string keys, and
it is read by the same rules as the flag's argument on the command line.

A nil means no value, and covers every nil: a nil interface, a nil pointer, a
nil slice and a nil map. A pointer that is not nil is dereferenced, so the
getter may return a field of a decoded struct. A list or a map that is empty
but not nil is a value, and replaces the flag's default. `Parse` moves on to
the next binding when a getter has no value.

A getter must not call `Parse` or `Set`: it runs inside `Parse`, and both report
an error instead of recursing. A getter also cannot rely on another flag that
has a config binding, because those are still being resolved when it runs and it
sees their defaults.

`Parse` calls the getter, not `BindConfig`, so the config only has to be loaded
by the time `Parse` runs.

### A config file named by a flag

When the location of the config file is itself a flag, hand `Parse` the
function that loads it:

```go
config := ophio.New(".")

var configFile, listen string
fs.NewVar(&configFile, "config", "app.yaml", "config file").BindEnv("APP_CONFIG")
fs.NewVar(&listen, "listen", ":8090", "address to listen on").BindConfig(config.Get, "server.listen")

fs.SetConfigLoader(func() error {
	return config.Load(file.Provider(configFile), yaml.Parser())
})

if err := fs.Parse(os.Args[1:]); err != nil {
	log.Fatal(err) // loading config: open app.yaml: no such file or directory
}
```

`Parse` works in this order:

1. the command line;
2. every flag that has no `BindConfig`, so `--config` has its value whether it
   came from the command line, from `$APP_CONFIG` or from its default;
3. the loader, once;
4. every flag that has a `BindConfig`.

An error from the loader is returned by `Parse` as a `*ConfigLoadError`, and no
getter is called. The loader is not called when an earlier step failed. Like a
getter, it must not call `Parse` or `Set`.

### Where a value came from

`flag.Source()` reports where the value came from: `SourceDefault`,
`SourceFlag` (the command line or `fs.Set`), `SourceEnv` or `SourceConfig`.
`flag.IsSet()` reports whether it came from anywhere but the default, which is
the question behind "was this required flag provided?". Both are also on the
flag set by name: `fs.Source("port")` and `fs.IsSet("port")`.

Invalid values from bindings are all reported together, each
as an `InvalidBoundValueError`. With a config loader, an invalid value for a
flag the loader can see is reported before anything is loaded.

A value that is there but is not valid for the flag is an error, and `Parse`
does not fall back to the binding bound after it: a broken config file should
not be swallowed because the binding above it happened to be empty.

The error names the flag, where the value came from and what it was, and carries
the cause, so the message is actionable on its own:

```
invalid value "abc" for "--port" flag from environment variable APP_PORT: must be an integer
invalid value "abc" for "--port" flag from config key server.port: must be an integer
```

A value from a getter can be a pointer; `InvalidBoundValueError` reports the
value it points at, never its address.

`ParseAll` leaves setting the flags to the function it takes, so it does not
apply the bindings.

ophio's flag provider goes the other way and copies flag values into the
config. Use bindings or the provider for a key, not both.

## Moving from spf13/pflag

| `spf13/pflag` | `gpflag` |
| --- | --- |
| `fs.Int("n", 1, "usage")`, `fs.IntP`, `fs.IntVar`, `fs.IntVarP`, and the same for other types | `fs.New("n", 1, "usage")`, `fs.NewP`, `fs.NewVar`, `fs.NewVarP` |
| `fs.Float32("qps", 50, "usage")` | `fs.New[float32]("qps", 50, "usage")`, because a plain `50` makes an `int` flag |
| `fs.Var(value, "name", "usage")`, `fs.VarP(value, "name", "n", "usage")` | `fs.New("name", value, "usage")`, `fs.NewP("name", "n", value, "usage")` |
| `flag := fs.VarPF(&level, "level", "l", "usage")` | `flag := fs.NewVarP(&level, "level", "l", level, "usage")` |
| `fs.GetInt("n")` | `fs.TryGet[int]("n")` |
| `pflag.CommandLine`, `pflag.Parse()` | `fs := gpflag.NewFlagSet(os.Args[0], gpflag.ExitOnError)`, `fs.Parse(os.Args[1:])` |
| `flag.Changed`, `fs.Changed("n")` | `flag.Source() == gpflag.SourceFlag` for the command line alone, or `flag.IsSet()` and `fs.IsSet("n")` for any value that is not the default |
| `pflag.PFlagFromGoFlag` | `gpflag.FlagFromGoFlag` |

A user of your program can see these changes:

- Help text. A boolean flag prints as `--debug[=true|false]`, and a zero default
  such as `(default [])` or `(default 0s)` is not printed. Call
  `Flag.SetUsageSyntax` to replace the text after a flag's name: `""` prints a
  plain `--debug`.
- The error for a bad value. `--n=abc` gives `must be an integer`, not
  `strconv.ParseInt: parsing "abc": invalid syntax`.
- A deprecation warning names the flag as the user typed it, for example
  `--old_name` when a normalize function maps `_` to `-`.

## Supported values

- Booleans, strings, all signed/unsigned integers, `uintptr`, floats, complex
  numbers, and named versions of these types. Integer syntax follows
  `strconv.ParseInt`/`ParseUint` with base 0. Destination-width overflow is rejected.
- Slices of scalar values, including named slice/element types. A `[]byte` is a
  numeric CSV list. Use `types.Hex` or `types.Base64` for encoded binary data.
- String-keyed maps with scalar values, including named string keys.
- `time.Duration`, `time.Time` (RFC3339Nano), `net.IP`, `net.IPMask`, and `net.IPNet`.
  These also work as collection elements. Empty scalar IP input retains its
  existing value, as in `pflag`.
- Types implementing `encoding.TextUnmarshaler`, including standard-library
  values such as `netip.Addr`. `encoding.TextMarshaler` supplies formatting when
  available; otherwise formatting uses `fmt.Sprint`.
- `func(string) error` callbacks, called for each occurrence.
- Custom values: a type whose pointer implements `gpflag.Value`, or a non-nil
  pointer that is itself a `Value`. Bind one you already hold with
  `fs.NewVar(&level, "level", level, "usage")`. The
  flag's `Value` is the caller's own pointer, never a wrapper.

`Value.Type()` and help output name native flags by kind (`uint16`,
`uint16Slice`, `stringToUint16`), including for named types such as
`type Port uint16`. `TextUnmarshaler` types are named `text`. The exact Go type is still what `Get[Port]` requires.

Native collections accept CSV. The first successful occurrence replaces the
default, and later occurrences append to slices or merge maps:

```go
fs.New("tags", []string{"default"}, "tags")
// Providing "--tags=a,b --tags=c" appends to []string{"a", "b", "c"}

fs.New("limits", map[string]int{"default": 1}, "limits")
// Providing "--limits=a=2,b=3 --limits=a=4" merges to map[string]int{"a": 4, "b": 3}
```

Slice/map defaults are copied, so parsing does not modify the supplied default.
Nil and empty defaults remain distinct until explicitly set. An empty CSV value
creates an empty collection. Invalid native parsing does not modify storage or
advance first-occurrence state. Slice flags expose `SliceValue` for append,
replace, and string-list access. Maps keep stable working storage across parses;
formatting sorts keys for deterministic help output.

String maps retain `pflag`'s single-assignment rule: `--define=a=1,2` assigns
`"1,2"` to `a`. Multiple assignments use CSV; quote entire `key=value` fields to
preserve commas, equals signs, or newlines. Multiple unquoted CSV records in one
argument are rejected.

## Special types

`github.com/naja-go/gpflag/pkg/types` provides `spf13/pflag` aligned types:

| Type | Behavior |
| --- | --- |
| `Count` | Increments without an argument; `-vvv` produces 3. Explicit values set the count. |
| `StringArray` | Each occurrence is one string, without CSV splitting. `--item=` retains one empty string. |
| `Hex` | Hexadecimal bytes, displayed uppercase. |
| `Base64` | Standard padded base64 bytes. |
| `BoolFunc` | Callback accepting boolean no-argument syntax. |
| `Time` | Embedded `time.Time` with a `Formats []string` list of accepted layouts. |

Custom `Value` implementations take precedence over native parsing. A `Value`
may also implement these optional interfaces:

| Interface | Method | Effect |
| --- | --- | --- |
| `BoolFlag` | `IsBoolFlag() bool` | The flag may be given without an argument, meaning `true`. |
| `NoOptDefaulter` | `NoOptDefValue() string` | Supplies the text parsed when the flag has no argument. |
| `FirstSetter` | `SetFirst(text string, first bool) error` | Called instead of `Set`; `first` is true until the flag is set on the command line. |
| `Getter` | `Get() any` | Supplies the value for `Get[T]` when the `Value` is not a `*T`. |

The hooks apply however the flag is registered: `New`, `NewVar`, or `AddFlag`
with a hand-built `Flag`. They are applied by the `FlagSet`, so calling
`Value.Set` directly bypasses `SetFirst`. That includes the standard library:
after `CopyToGoFlagSet`, a `StringArray` parsed by Go's `flag` appends to its
default. Custom setters are responsible for
leaving their own storage unchanged on error.

## POSIX/GNU behavior

- Long options: `--port=8080` or `--port 8080`.
- Shorthands: `-p8080`, `-p=8080`, or `-p 8080`; combined booleans: `-abc`.
- Boolean no-argument syntax, explicit `--debug=false`, and `NoOptDefVal`.
- Interspersed arguments, `--` termination, `ArgsLenAtDash`, and optional
  `SetInterspersed(false)`.
- Name normalization, sorted/registration-order visits, hidden/deprecated flags,
  shorthand deprecation, annotations, and wrapped help with backtick placeholders.
- Continue/exit/panic error handling and configurable unknown-flag handling.
- `AddGoFlagSet`, `CopyToGoFlagSet`, and `ParseSkippedFlags` for standard-library
  flag integration. Shared values are not reinitialized during copying.

## Development

```sh
make build
make test
make lint
```

## License

`gpflag` is forked from [`spf13/pflag`](https://github.com/spf13/pflag), which is
itself derived from Go's [`flag`](https://pkg.go.dev/flag) package. It is
distributed under the same BSD-style [license](LICENSE), which retains the
original copyright notices.

See the [LICENSE](LICENSE).
