package bflags

import (
	"fmt"
	"io"
	"os"
	"reflect"
	"regexp"
	"strings"

	"github.com/bvisness/ingot/wrapwriter"
)

const descIndent = 1
const gap = 2
const maxLineLength = 100

type Command[Args any] struct {
	Description string

	args  Args
	flags []flag
}

func NewCommand[Args any](description string) *Command[Args] {
	c := &Command[Args]{Description: description}
	c.flags = getFlags(&c.args)
	return c
}

// Parses the command using [os.Args].
func (c *Command[Args]) Parse() (*Args, error) {
	return c.ParseArgs(os.Args)
}

var reFlagLong = regexp.MustCompile(`^--([a-z][a-z-]*)(=(.*))?$`)
var reFlagShort = regexp.MustCompile(`^-([a-z]+)$`)

// Parses the command using arbitrary args.
func (c *Command[Args]) ParseArgs(args []string) (*Args, error) {
	validFlags := make(map[string]*flag)
	for i := range c.flags {
		f := &c.flags[i]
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
	for i := 0; i < len(args); i++ {
		arg := args[i]

		// If we are expecting a value for a flag, just read it verbatim.
		if expectValueFor != "" {
			if arg == "--" || len(args) <= i {
				f := validFlags[expectValueFor]
				return nil, fmt.Errorf(`missing value for flag --%s`, f.Name)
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
				return nil, fmt.Errorf(`"%s" is not a valid flag`, arg)
			}
			name, equalsAndValue, value := m[1], m[2], m[3]

			f, err := getFlag(name, arg)
			if err != nil {
				return nil, err
			}

			if equalsAndValue != "" {
				if !f.NeedsValue() {
					return nil, fmt.Errorf(`flag --%s should not have a value`, name)
				}
				kvArgs[name] = flagValue{HasValue: true, Value: value}
			} else if f.NeedsValue() {
				expectValueFor = name
			} else {
				kvArgs[name] = flagValue{HasValue: false}
			}

			continue
		}

		// Parse short flags, e.g. `-abc c-value`.
		if strings.HasPrefix(arg, "-") {
			m := reFlagShort.FindStringSubmatch(arg)
			if m == nil {
				return nil, fmt.Errorf(`"%s" is not a valid flag`, arg)
			}
			shorts := m[1]

			// Parse all short flags except the last (which cannot have values).
			for _, name := range shorts[:len(shorts)-1] {
				name := string(name)

				f, err := getFlag(name, "-"+name)
				if err != nil {
					return nil, err
				}

				if f.NeedsValue() {
					return nil, fmt.Errorf(`flag -%s must have a value`, name)
				}
				kvArgs[name] = flagValue{HasValue: false}
			}

			// Then parse the last one.
			name := shorts[len(shorts)-1:]
			f, err := getFlag(name, "-"+name)
			if err != nil {
				return nil, err
			}
			if f.NeedsValue() {
				expectValueFor = name
			} else {
				kvArgs[name] = flagValue{HasValue: false}
			}

			continue
		}

		// Parse positional args.
		posArgs = append(posArgs, arg)
	}

	// Read from the parsed string values into the destination struct.
	// TODO

	return &c.args, nil
}

func (c *Command[Args]) PrintUsage(w io.Writer, programName string) {
	out := wrapwriter.NewWriter(w, maxLineLength)
	var hasPositional bool

	type FakeHelp struct{ V bool }
	flags := []flag{{
		Name:        "help",
		Help:        "Display this help and exit.",
		StructField: reflect.ValueOf(FakeHelp{}).Type().Field(0),
		AllowShort:  true,
	}}
	flags = append(flags, c.flags...)

	// Format flag descriptions ahead of time
	maxDescWidth := 0
	for i := range flags {
		f := &flags[i]
		f.desc = flagDesc(*f)
		maxDescWidth = max(maxDescWidth, len(f.desc))
	}

	// Emit usage (minus help)
	const usageIndent = len("usage: ")
	out.Writef(usageIndent, "usage: %s", programName)
	for _, f := range flags {
		if !f.Positional && f.Name != "help" {
			out.Writef(usageIndent, " %s", flagUsage(f))
		}
	}
	for _, f := range flags {
		if f.Positional {
			hasPositional = true
			out.Writef(usageIndent, " %s", flagUsage(f))
		}
	}
	out.Write(0, "\n")
	if c.Description != "" {
		out.Write(0, "\n")
		out.Write(0, c.Description)
		out.Write(0, "\n")
	}
	if hasPositional {
		out.Write(0, "\n")
		out.Write(descIndent, "positional arguments:\n")
		for _, f := range flags {
			if f.Positional {
				printFlagHelp(out, f, maxDescWidth)
			}
		}
	}
	out.Writef(0, "\n")
	out.Writef(descIndent, "options:\n")
	for _, f := range flags {
		if !f.Positional {
			printFlagHelp(out, f, maxDescWidth)
		}
	}
	out.Writef(0, "\n")
}

type flag struct {
	Name        string
	Help        string
	StructField reflect.StructField
	Value       reflect.Value

	Required   bool
	Default    string
	Positional bool
	AllowShort bool

	// updated lazily
	desc string // e.g. "-f [FOO], --foo [FOO]"
}

func (f *flag) NeedsValue() bool {
	return f.StructField.Type.Kind() != reflect.Bool
}

// Gets e.g. "[--foo FOO]".
func flagUsage(f flag) string {
	hint := typeHint(f.StructField.Type.Kind())

	var b strings.Builder
	if !f.Required {
		b.WriteString("[")
	}
	if f.Positional {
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
	if f.Positional {
		return f.Name
	}

	hint := typeHint(f.StructField.Type.Kind())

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

	out.Write(descIndent, f.desc)
	out.PadTo(helpIndent)
	out.Write(helpIndent, f.Help)
	if f.Default != "" {
		out.Writef(helpIndent, " (default: %s)", f.Default)
	}
	out.Write(descIndent, "\n")
}

var reFlagName = regexp.MustCompile(`^[a-z]+(-[a-z]+)*$`)

func getFlags(args any) []flag {
	rv := reflect.ValueOf(args)
	rt := rv.Type()
	if rt.Kind() != reflect.Pointer || rt.Elem().Kind() != reflect.Struct {
		panic("args must be pointer to struct")
	}

	var flags []flag
	var shortFlags [26]bool
	for field, fieldValue := range rv.Elem().Fields() {
		flagNameAndOptions := field.Tag.Get("flag")
		if !field.IsExported() || flagNameAndOptions == "" {
			continue
		}
		help := field.Tag.Get("flaghelp")
		deflt := field.Tag.Get("flagdefault")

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
			Name:        name,
			Help:        help,
			StructField: field,
			Value:       fieldValue,

			Default: deflt,
		}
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
			case "short":
				f.AllowShort = true
				_assert('a' <= f.Name[0] && f.Name[0] <= 'z')
				if f.Name[0] == 'h' {
					panic(fmt.Errorf("for arg %s: short flags that start with \"h\" are forbidden because of --help", f.Name))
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
		flags = append(flags, f)
	}

	// TODO(ben): Validate required-ness of positional args (presumably only one can be optional
	// at the end, or something)

	// TODO(ben): Allow arrays of everything (including positional args), and
	// validate that for positional args this only goes at the end or something

	return flags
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
