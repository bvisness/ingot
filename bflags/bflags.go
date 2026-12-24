package bflags

import (
	"fmt"
	"io"
	"reflect"
	"regexp"
	"strings"
)

const indent = 1
const gap = 2
const wrapAt = 80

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
	desc          string // e.g. "-f [FOO], --foo [FOO]"
	formattedHelp string // Help text with extras and wrapped according to the width of `desc` and `wrapAt`.
}

func (c *command) printUsage(w io.Writer, programName string) {
	// TODO: Wrap all the text in here
	var hasPositional bool

	// Format flag descriptions / help ahead of time
	maxDescWidth := 0
	for i := range c.Flags {
		f := &c.Flags[i]
		f.desc = flagDesc(*f)
		f.formattedHelp = "(" + f.StructField.Type.Kind().String() + ") " + f.Help // TODO(ben): Wrap this after computing maxDescWidth across all flags

		maxDescWidth = max(maxDescWidth, len(f.desc))
	}

	// Emit usage
	fmt.Fprintf(w, "usage: %s", programName)
	for _, f := range c.Flags {
		if !f.Positional {
			fmt.Fprintf(w, " %s", flagUsage(f))
		}
	}
	for _, f := range c.Flags {
		if f.Positional {
			hasPositional = true
			fmt.Fprintf(w, " %s", flagUsage(f))
		}
	}
	fmt.Fprint(w, "\n")
	if c.Description != "" {
		fmt.Fprint(w, "\n")
		fmt.Fprint(w, c.Description)
		fmt.Fprint(w, "\n")
	}
	if hasPositional {
		fmt.Fprint(w, "\n")
		fmt.Fprint(w, "positional arguments:\n")
		for _, f := range c.Flags {
			if f.Positional {
				fmt.Fprint(w, strings.Repeat(" ", indent))
				fmt.Fprint(w, f.desc)
				fmt.Fprint(w, strings.Repeat(" ", maxDescWidth-len(f.desc)+gap))
				fmt.Fprint(w, f.formattedHelp)
			}
		}
		fmt.Fprint(w, "\n")
	}
	fmt.Fprintf(w, "\n")
	fmt.Fprintf(w, "options:\n")
	fmt.Fprintf(w, " -h, --help\n")
	for _, f := range c.Flags {
		if !f.Positional {
			fmt.Fprint(w, strings.Repeat(" ", indent))
			fmt.Fprint(w, f.desc)
			fmt.Fprint(w, strings.Repeat(" ", maxDescWidth-len(f.desc)+gap))
			fmt.Fprint(w, f.formattedHelp)
		}
	}
	fmt.Fprintf(w, "\n")
}

// Gets e.g. "[--foo FOO]".
func flagUsage(f flag) string {
	needsValue := f.StructField.Type.Kind() != reflect.Bool
	nameUpper := strings.ToUpper(f.Name)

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
			b.WriteString(nameUpper)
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
	nameUpper := strings.ToUpper(f.Name)

	var b strings.Builder
	if f.AllowShort {
		b.WriteString("-")
		b.WriteByte(f.Name[0])
		if needsValue {
			b.WriteString(" ")
			b.WriteString(nameUpper)
		}
		b.WriteString(", ")
	}
	b.WriteString("--")
	b.WriteString(f.Name)
	if needsValue {
		b.WriteString(" ")
		b.WriteString(nameUpper)
	}

	return b.String()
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
				assert('a' <= f.Name[0] && f.Name[0] <= 'z')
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

	return flags
}
