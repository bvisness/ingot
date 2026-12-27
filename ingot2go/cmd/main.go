package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"

	"github.com/bvisness/ingot/bflags"
	"github.com/bvisness/ingot/ingot2go"
	"github.com/bvisness/ingot/utils"
)

type Args struct {
	_ bflags.Help `flaghelp:"Convert Ingot templates to Go source code."`

	Files   []string `flag:"files,positional" flaghelp:"Ingot source files."`
	Version bool     `flag:"version,short" flaghelp:"Print the current version and exit."`
}

func main() {
	var args Args
	bflags.Parse(&args)

	if args.Version {
		fmt.Printf("%s\n", version())
		os.Exit(0)
	}

	for _, filename := range args.Files {
		f, err := os.Open(filename)
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(os.Stderr, "ERROR: File %s does not exist\n", os.Args[1])
			os.Exit(1)
		} else if err != nil {
			panic(err)
		}
		defer f.Close()
		ingotSource := utils.Must1(io.ReadAll(f))

		out := utils.Must1(os.OpenFile(os.Args[1]+".go", os.O_RDWR|os.O_CREATE, 0644))
		defer out.Close()
		ingot2go.ParseFile(os.Args[1], ingotSource, out)
	}
}

func version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "ingot-unknown"
	}
	var rev, modified string
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			if s.Value == "true" {
				modified = "-modified"
			}
		}
	}
	return rev + modified
}
