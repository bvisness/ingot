package bflags

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"github.com/bvisness/ingot/wrapwriter"
)

const descIndent = 1
const gap = 2
const maxLineLength = 100

type Help struct{}
type Subcommand string

var reFlagName = regexp.MustCompile(`^[a-z]+(-[a-z]+)*$`)
var reFlagLong = regexp.MustCompile(`^--([a-z][a-z-]*)(=(.*))?$`)
var reFlagShort = regexp.MustCompile(`^-([a-z]+)$`)

var commandCache = make(map[reflect.Type]*Command)

type ParseOptions struct {
	OnHelp  func(cmd *Command)
	OnError func(cmd *Command, err error)
}

func Parse[Args any](out *Args) {
	NewCommandFor[Args]().Parse(out)
}

func ParseEx[Args any](out *Args, args []string, opts ParseOptions) {
	NewCommandFor[Args]().ParseEx(out, args, opts)
}

// Parses the command using [os.Args]. Help is printed to [os.Stderr] and will
// exit with code 0. Errors are printed to [os.Stderr] and will exit with code
// 1.
func (cmd *Command) Parse(out any) {
	cmd.ParseEx(out, os.Args, ParseOptions{
		OnHelp: func(cmd *Command) {
			cmd.PrintUsage(true)
			os.Exit(0)
		},
		OnError: func(cmd *Command, err error) {
			fmt.Fprintf(os.Stderr, "ERROR: %s\n", err.Error())
			os.Exit(1)
		},
	})
}

// Parses arguments without default behaviors.
func (cmd *Command) ParseEx(out any, args []string, opts ParseOptions) {
	o := reflect.ValueOf(out)
	if o.Type().Kind() != reflect.Pointer || o.Type().Elem() != cmd.ArgsType {
		panic(fmt.Errorf("out value must be a pointer to the command's args type %s", cmd.ArgsType.String()))
	}

	validFlags := make(map[string]*flag)
	for i := range cmd.flags {
		f := &cmd.flags[i]
		validFlags[f.Name] = f
		if f.AllowShort {
			validFlags[f.Name[0:1]] = f
		}
	}

	// Parse all positional/flag arguments before validating
	type flagValue struct {
		HasValue bool
		Value    string
	}
	kvArgs := make(map[string]flagValue)
	var posArgs []string
	seenFlags := make(map[*flag]struct{})
	positionalOnly := false
	var expectValueFor string
	getFlag := func(name, formattedName string) (*flag, error) {
		f, ok := validFlags[name]
		if !ok {
			return nil, fmt.Errorf(`unknown flag %s`, formattedName)
		}
		if _, ok := seenFlags[f]; ok {
			return nil, fmt.Errorf(`more than one occurrence of flag %s`, formattedName)
		}
		seenFlags[f] = struct{}{}
		return f, nil
	}
	for i := 1; i < len(args); i++ {
		arg := args[i]

		// If we are expecting a value for a flag, just read it verbatim.
		if expectValueFor != "" {
			if arg == "--" || len(args) <= i {
				f := validFlags[expectValueFor]
				opts.OnError(cmd, fmt.Errorf(`missing value for flag --%s`, f.Name))
				return
			}

			kvArgs[expectValueFor] = flagValue{
				HasValue: true,
				Value:    arg,
			}
			expectValueFor = ""
			continue
		}

		// Treat `--` as a separator indicating only positional args afterward.
		if !positionalOnly && arg == "--" {
			positionalOnly = true
			continue
		}

		// Parse long flags, e.g. `--foo` or `--bar=baz`.
		if strings.HasPrefix(arg, "--") {
			m := reFlagLong.FindStringSubmatch(arg)
			if m == nil {
				opts.OnError(cmd, fmt.Errorf(`"%s" is not a valid flag`, arg))
				return
			}
			name, equalsAndValue, value := m[1], m[2], m[3]

			f, err := getFlag(name, arg)
			if err != nil {
				opts.OnError(cmd, err)
				return
			}

			if equalsAndValue != "" {
				if !f.NeedsValue() {
					opts.OnError(cmd, fmt.Errorf(`flag --%s should not have a value`, name))
					return
				}
				kvArgs[name] = flagValue{HasValue: true, Value: value}
			} else if f.NeedsValue() {
				expectValueFor = name
			} else {
				kvArgs[f.Name] = flagValue{HasValue: false}
			}

			// Early out if we saw the help flag (so we don't validate anything else).
			if f.Name == "help" {
				opts.OnHelp(cmd)
				return
			}

			continue
		}

		// Parse short flags, e.g. `-abc c-value`.
		if strings.HasPrefix(arg, "-") {
			m := reFlagShort.FindStringSubmatch(arg)
			if m == nil {
				opts.OnError(cmd, fmt.Errorf(`"%s" is not a valid flag`, arg))
				return
			}
			shorts := m[1]

			// Parse all short flags except the last (which cannot have values).
			for _, name := range shorts[:len(shorts)-1] {
				name := string(name)

				f, err := getFlag(name, "-"+name)
				if err != nil {
					opts.OnError(cmd, err)
					return
				}

				if f.NeedsValue() {
					opts.OnError(cmd, fmt.Errorf(`flag -%s must have a value`, name))
					return
				}
				kvArgs[f.Name] = flagValue{HasValue: false}
				if f.Name == "help" {
					opts.OnHelp(cmd)
					return
				}

			}

			// Then parse the last one.
			name := shorts[len(shorts)-1:]
			f, err := getFlag(name, "-"+name)
			if err != nil {
				opts.OnError(cmd, err)
				return
			}
			if f.NeedsValue() {
				expectValueFor = f.Name
			} else {
				kvArgs[f.Name] = flagValue{HasValue: false}
			}
			if f.Name == "help" {
				opts.OnHelp(cmd)
				return
			}

			continue
		}

		// Parse positional args.
		posArgs = append(posArgs, arg)
	}

	// Read from the parsed string values into the destination struct.
	rv := o.Elem()
	rv.SetZero()
	nextPosArg := 0
	for _, f := range cmd.flags {
		if f.Name == "help" {
			continue
		}

		// TODO: Make sure our earlier reflection process rejects nested structs.
		rf := rv.Field(f.FieldIndex[0])

		if f.Positional {
			// For positional args, make sure we have enough and then parse the next.
			if len(posArgs) <= nextPosArg {
				opts.OnError(cmd, fmt.Errorf("ran out of positional args for flag \"%s\"", f.Name))
				return
			}
			if err := parseValue(rf, posArgs[nextPosArg]); err != nil {
				opts.OnError(cmd, err)
				return
			}
			nextPosArg += 1
		} else {
			// For flag args, either parse and assign the value if present, or assign
			// the default / fail depending on whether it was required.
			if v, ok := kvArgs[f.Name]; ok {
				_assert(f.NeedsValue() == v.HasValue)
				if f.NeedsValue() {
					if err := parseValue(rf, v.Value); err != nil {
						opts.OnError(cmd, err)
						return
					}
				} else {
					rf.SetBool(true)
				}
			} else {
				if f.Required {
					opts.OnError(cmd, fmt.Errorf("required flag --%s was not provided", f.Name))
					return
				} else if f.Default != "" {
					if err := parseValue(rf, f.Default); err != nil {
						opts.OnError(cmd, err)
						return
					}
				}
			}
		}
	}
}

func (cmd *Command) PrintUsage(long bool) {
	cmd.PrintUsageEx(long, os.Stderr, filepath.Base(os.Args[0]))
}

func (cmd *Command) PrintUsageEx(long bool, w io.Writer, programName string) {
	out := wrapwriter.NewWriter(w, maxLineLength)
	var hasPositional, hasSubcommands bool

	// Get maximum flag desc width for later formatting.
	maxDescWidth := 0
	for _, f := range cmd.flags {
		maxDescWidth = max(maxDescWidth, len(f.Desc))
		if f.Positional {
			hasPositional = true
		}
		if f.Command {
			hasSubcommands = true
		}
	}

	// Emit usage
	const usageIndent = len("usage: ")
	out.Writef(usageIndent, "usage: %s", programName)
	for _, f := range cmd.flags {
		if !f.Positional && !f.Command {
			out.Writef(usageIndent, " %s", flagUsage(f))
		}
	}
	for _, f := range cmd.flags {
		if f.Positional {
			out.Writef(usageIndent, " %s", flagUsage(f))
		}
	}
	out.Write(0, "\n")
	if !long {
		return
	}

	if cmd.Description != "" {
		out.Write(0, "\n")
		out.Write(0, cmd.Description)
		out.Write(0, "\n")
	}
	if hasSubcommands {
		out.Write(0, "\n")
		out.Write(descIndent, "commands:\n")
		for _, f := range cmd.flags {
			if f.Command {
				printFlagHelp(out, f, maxDescWidth)
			}
		}
	}
	if hasPositional {
		out.Write(0, "\n")
		out.Write(descIndent, "positional arguments:\n")
		for _, f := range cmd.flags {
			if f.Positional {
				printFlagHelp(out, f, maxDescWidth)
			}
		}
	}
	out.Writef(0, "\n")
	out.Writef(descIndent, "options:\n")
	for _, f := range cmd.flags {
		if !f.Positional && !f.Command {
			printFlagHelp(out, f, maxDescWidth)
		}
	}
	out.Writef(0, "\n")
}

type Command struct {
	Name        string // if empty, argv[0]
	Description string // from a [Help] field
	ArgsType    reflect.Type
	Parent      *Command

	flags []flag
}

type flag struct {
	Name       string
	Help       string
	Desc       string // e.g. "-f [FOO], --foo [FOO]"
	Type       reflect.Type
	FieldIndex []int

	Required   bool
	Default    string
	Positional bool
	Command    bool // Indicates that this field is the args struct for a sub-command.
	AllowShort bool
}

func (f *flag) NeedsValue() bool {
	return f.Type.Kind() != reflect.Bool
}

func (f *flag) IsCommandDiscriminator() bool {
	return f.Type == reflect.TypeFor[Subcommand]()
}

// Gets e.g. "[--foo FOO]".
func flagUsage(f flag) string {
	_assert(!f.Command)

	hint := typeHint(f.Type.Kind())

	var b strings.Builder
	if !f.Required {
		b.WriteString("[")
	}
	if f.Positional || f.IsCommandDiscriminator() {
		b.WriteString(f.Name)
	} else {
		if f.AllowShort {
			b.WriteString("-")
			b.WriteByte(f.Name[0])
		} else {
			b.WriteString("--")
			b.WriteString(f.Name)
		}
		if f.NeedsValue() {
			b.WriteString(" ")
			b.WriteString(hint)
		}
	}
	if !f.Required {
		b.WriteString("]")
	}

	return b.String()
}

// Gets e.g. "-f <int>, --foo <int>".
func flagDesc(f flag) string {
	if f.Positional || f.Command || f.IsCommandDiscriminator() {
		return f.Name
	}

	hint := typeHint(f.Type.Kind())

	var b strings.Builder
	if f.AllowShort {
		b.WriteString("-")
		b.WriteByte(f.Name[0])
		if f.NeedsValue() {
			b.WriteString(" ")
			b.WriteString(hint)
		}
		b.WriteString(", ")
	}
	b.WriteString("--")
	b.WriteString(f.Name)
	if f.NeedsValue() {
		b.WriteString(" ")
		b.WriteString(hint)
	}

	return b.String()
}

func printFlagHelp(out *wrapwriter.Writer, f flag, maxDescWidth int) {
	helpIndent := descIndent + maxDescWidth + gap

	out.Write(descIndent, f.Desc)
	out.PadTo(helpIndent)
	out.Write(helpIndent, f.Help)
	if f.Default != "" {
		out.Writef(helpIndent, " (default: %s)", f.Default)
	}
	out.Write(descIndent, "\n")
}

func NewCommandFor[Args any]() *Command {
	return getCommand(reflect.TypeFor[Args](), "", nil)
}

func NewCommand(argsType reflect.Type) *Command {
	return getCommand(argsType, "", nil)
}

func getCommand(rt reflect.Type, name string, parent *Command) *Command {
	if rt.Kind() != reflect.Struct {
		panic("args must be a struct")
	}

	if cached, ok := commandCache[rt]; ok {
		return cached
	}

	cmd := &Command{
		Name:     name,
		ArgsType: rt,
		Parent:   parent,
	}
	var shortFlags [26]bool

	cmd.flags = append(cmd.flags, flag{
		Name: "help",
		Help: "Print this help and exit.",
		Type: reflect.TypeFor[bool](),
		// No field index, because this field is fake.

		AllowShort: true,
	})

	hasSubcommands := false
	for field := range rt.Fields() {
		flagNameAndOptions := field.Tag.Get("flag")
		help := field.Tag.Get("flaghelp")
		deflt := field.Tag.Get("flagdefault")

		// Check for command-level help first.
		if field.Type == reflect.TypeFor[Help]() {
			cmd.Description = help
			continue
		}

		// Otherwise, skip private or non-flag fields.
		if !field.IsExported() || flagNameAndOptions == "" {
			continue
		}

		split := strings.Split(flagNameAndOptions, ",")
		name := split[0]
		opts := split[1:]

		if !reFlagName.MatchString(name) {
			panic(fmt.Errorf("\"%s\" is not a valid flag name", name))
		}
		if name == "help" {
			panic(fmt.Errorf("for arg %s: the \"help\" flag is reserved", name))
		}

		f := flag{
			Name:       name,
			Help:       help,
			Type:       field.Type,
			FieldIndex: field.Index,

			Default: deflt,
		}
		if field.Type == reflect.TypeFor[Subcommand]() {
			if len(cmd.flags) > 1 {
				panic(fmt.Errorf("flag of type Subcommand must come before all other flags"))
			}
			if deflt != "" {
				panic(fmt.Errorf("flag of type Subcommand cannot have a default value"))
			}
			if len(opts) > 0 {
				panic(fmt.Errorf("flag of type Subcommand cannot have extra options"))
			}
			if help == "" {
				help = "Which sub-command to run."
			}
			cmd.flags = append(cmd.flags, flag{
				Name:       name,
				Help:       help,
				Type:       field.Type,
				FieldIndex: field.Index,

				Required: true,
			})
			hasSubcommands = true
		} else {
			for _, opt := range opts {
				switch opt {
				case "required":
					f.Required = true
					if f.Default != "" {
						panic(fmt.Errorf("for arg %s: required arguments cannot have a default value", f.Name))
					}
				case "positional":
					f.Positional = true
					if field.Type.Kind() == reflect.Bool {
						panic(fmt.Errorf("for arg %s: positional arguments cannot be boolean", f.Name))
					}
				case "command":
					f.Command = true
					if len(opts) > 1 {
						panic(fmt.Errorf("for arg %s: sub-command arguments cannot have any options besides \"command\"", f.Name))
					}
					if !hasSubcommands {
						panic(fmt.Errorf("for arg %s: sub-command arguments are not allowed unless you have a discriminator field of type Command", f.Name))
					}
				case "short":
					f.AllowShort = true
					_assert('a' <= f.Name[0] && f.Name[0] <= 'z')
					if f.Name[0] == 'h' {
						panic(fmt.Errorf("for arg %s: short flags that start with \"h\" are reserved for --help", f.Name))
					}
					previousShort := &shortFlags[f.Name[0]-'a']
					if *previousShort {
						panic(fmt.Errorf("for arg %s: cannot have two short flags that start with \"%c\"", f.Name, f.Name[0]))
					}
					*previousShort = true
				}
			}

			if f.Positional && f.AllowShort {
				panic(fmt.Errorf("for arg %s: `short` is not compatible with `positional`", f.Name))
			}
			cmd.flags = append(cmd.flags, f)
		}
	}

	// Update flag descriptions.
	for i := range cmd.flags {
		cmd.flags[i].Desc = flagDesc(cmd.flags[i])
	}

	// TODO(ben): Validate required-ness of positional args (presumably only one can be optional
	// at the end, or something)

	// TODO(ben): Allow arrays of everything (including positional args), and
	// validate that for positional args this only goes at the end or something

	commandCache[rt] = cmd
	return cmd
}

func typeHint(kind reflect.Kind) string {
	switch kind {
	case reflect.Bool:
		return "<bool>"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "<int>"
	case reflect.String:
		return "<str>"
	default:
		return "<???>"
	}
}

func parseValue(out reflect.Value, v string) error {
	switch out.Kind() {
	case reflect.Bool:
		panic("should not see bools on this path")
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(v, 10, out.Type().Bits())
		if errors.Is(err, strconv.ErrRange) {
			return fmt.Errorf("value %s out of range for type %s", v, out.Kind().String())
		} else if errors.Is(err, strconv.ErrSyntax) {
			return fmt.Errorf("value \"%s\" is not a valid %s", v, out.Kind().String())
		} else {
			_assert(err == nil)
		}
		out.SetInt(n)
	case reflect.Uint, reflect.Uintptr, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(v, 10, out.Type().Bits())
		if errors.Is(err, strconv.ErrRange) {
			return fmt.Errorf("value %s out of range for type %s", v, out.Kind().String())
		} else if errors.Is(err, strconv.ErrSyntax) {
			return fmt.Errorf("value \"%s\" is not a valid %s", v, out.Kind().String())
		} else {
			_assert(err == nil)
		}
		out.SetUint(n)
	case reflect.String:
		out.SetString(v)
	default:
		panic(fmt.Errorf("unsupported field type %s", out.Kind()))
	}
	return nil
}
