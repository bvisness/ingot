package bflags

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParse(t *testing.T) {
	type Args struct {
		_ Help `flaghelp:"For a number of years work has been proceeding in order to bring perfection to the crudely conceived idea of a machine that would not only supply inverse reactive current for use in unilateral phase detractors, but would also be capable of automatically synchronizing cardinal grammeters.  Such a machine is the \"Turbo-Encabulator.\""`

		Filename          string `flag:"file,positional,required" flaghelp:"The file to read."`
		Out               string `flag:"out,short" flagdefault:"-" flaghelp:"Where to write the output file. Defaults to stdout."`
		Count             int    `flag:"n,short"`
		FrobnicationIndex int64  `flag:"frobnication,required" flaghelp:"Given a sufficient appreciation of the large quasi-piestic stresses in the gremlin studs, configure this parameter to the appropriate use of anhydrous nangling pins until a kryptonastic bolling shim can be tankered."`
		Version           bool   `flag:"version,short" flaghelp:"Print current version and exit."`
		notExported       string
	}
	cmd := NewCommandFor[Args]()
	t.Run("print usage", func(t *testing.T) {
		t.Log("Short:")
		cmd.PrintUsage(false)
		t.Log("Long:")
		cmd.PrintUsage(true)
	})
	t.Run("parse", func(t *testing.T) {
		var args Args
		ParseEx(&args, []string{"./test", "--frobnication=3", "--n", "10", "./input", "-o", "--/out"}, ParseOptions{
			OnHelp: func(cmd *Command) {},
			OnError: func(cmd *Command, err error) {
				panic(err)
			},
		})
		assert.Equal(t, Args{
			Filename:          "./input",
			Out:               "--/out",
			Count:             10,
			FrobnicationIndex: 3,
			Version:           false,
		}, args)
	})
	t.Run("subcommands", func(t *testing.T) {
		type Args struct {
			_       Help       `flaghelp:"Wow, sure are a lot of commands in here"`
			Command Subcommand `flag:"command"`

			Read struct {
				Inputs []string `flag:"input,positional"`
			} `flag:"read,command" flaghelp:"Read and pre-fabulate files."`
			Write struct {
				Outputs []string `flag:"output,positional"`
			} `flag:"write,command" flaghelp:"Write encabulated files."`
		}
		cmd := NewCommandFor[Args]()
		cmd.PrintUsage(true)
	})
}
