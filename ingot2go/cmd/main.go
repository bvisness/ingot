package main

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/bvisness/ingot/bflags"
	"github.com/bvisness/ingot/ingot2go"
	"github.com/bvisness/ingot/utils"
)

type Args struct {
	Help  bool     `flag:"help,short" flaghelp:"Print this help and exit."`
	Files []string `flag:"files,positional" flaghelp:"Ingot source files."`
}

// TODO: Delete this main or replace it with a real CLI (and maybe replace Cobra while you're at it eh???)
func main() {
	var args Args
	cmd := bflags.NewCommand[Args]("Convert Ingot templates to Go source code.")
	if err := cmd.Parse(&args); err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: %s\n", err.Error())
		cmd.PrintUsage(false)
		os.Exit(1)
	}

	if args.Help {
		cmd.PrintUsage(true)
		os.Exit(0)
	}

	f, err := os.Open(os.Args[1])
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
