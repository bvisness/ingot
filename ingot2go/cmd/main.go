package main

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/bvisness/ingot/ingot2go"
	"github.com/bvisness/ingot/utils"
)

// TODO: Delete this main or replace it with a real CLI (and maybe replace Cobra while you're at it eh???)
func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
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

func printUsage() {
	name := "ingot2go"
	if len(os.Args) > 0 {
		name = os.Args[0]
	}
	fmt.Fprintf(os.Stderr, "Usage: %s <file>\n", name)
}
