package bflags

import (
	"fmt"
	"io"
	"reflect"
	"regexp"
	"strings"

	"github.com/bvisness/ingot/wrapwriter"
)

const descIndent = 1
const gap = 2
const maxLineLength = 100

type command struct {
	Description string
	Flags       []flag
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

func (c *command) PrintUsage(w io.Writer, programName string) {
	out := wrapwriter.NewWriter(w, maxLineLength)
	var hasPositional bool

	type FakeHelp struct{ V bool }
	flags := []flag{{
		Name:        "help",
		Help:        "Display this help and exit.",
		StructField: reflect.ValueOf(FakeHelp{}).Type().Field(0),
		AllowShort:  true,
	}}
	flags = append(flags, c.Flags...)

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

// Gets e.g. "[--foo FOO]".
func flagUsage(f flag) string {
	needsValue := f.StructField.Type.Kind() != reflect.Bool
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
		if needsValue {
			b.WriteString(" ")
			b.WriteString(hint)
		}
	}
	if !f.Required {
		b.WriteString("]")
	}

	return b.String()
}

// Gets e.g. "-f [FOO], --foo [FOO]".
func flagDesc(f flag) string {
	if f.Positional {
		return f.Name
	}

	needsValue := f.StructField.Type.Kind() != reflect.Bool
	hint := typeHint(f.StructField.Type.Kind())

	var b strings.Builder
	if f.AllowShort {
		b.WriteString("-")
		b.WriteByte(f.Name[0])
		if needsValue {
			b.WriteString(" ")
			b.WriteString(hint)
		}
		b.WriteString(", ")
	}
	b.WriteString("--")
	b.WriteString(f.Name)
	if needsValue {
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
