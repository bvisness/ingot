package bflags

import (
	"os"
	"testing"
)

func TestGetFlags(t *testing.T) {
	type Args struct {
		Filename    string `flag:"file,positional,required" flaghelp:"The file to read."`
		Out         string `flag:"out,short" flagdefault:"-" flaghelp:"Where to write the output file. Defaults to stdout."`
		notExported string
	}
	var args Args
	cmd := command{
		Description: "Do the thing in a super useful way",
		Flags:       getFlags(&args),
	}
	cmd.printUsage(os.Stderr, "test")
}
