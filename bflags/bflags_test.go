package bflags

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCommand(t *testing.T) {
	type Args struct {
		Help              bool   `flag:"help,short" flaghelp:"Print this help and exit."`
		Filename          string `flag:"file,positional,required" flaghelp:"The file to read."`
		Out               string `flag:"out,short" flagdefault:"-" flaghelp:"Where to write the output file. Defaults to stdout."`
		Count             int    `flag:"n,short"`
		FrobnicationIndex int64  `flag:"frobnication,required" flaghelp:"Given a sufficient appreciation of the large quasi-piestic stresses in the gremlin studs, configure this parameter to the appropriate use of anhydrous nangling pins until a kryptonastic bolling shim can be tankered."`
		Version           bool   `flag:"version,short" flaghelp:"Print current version and exit."`
		notExported       string
	}
	cmd := NewCommand[Args]("For a number of years work has been proceeding in order to bring perfection to the crudely conceived idea of a machine that would not only supply inverse reactive current for use in unilateral phase detractors, but would also be capable of automatically synchronizing cardinal grammeters.  Such a machine is the \"Turbo-Encabulator.\"")
	t.Run("print usage", func(t *testing.T) {
		cmd.PrintUsage()
	})
	t.Run("parse", func(t *testing.T) {
		var args Args
		err := cmd.ParseArgs(&args, []string{"./test", "--frobnication=3", "--n", "10", "./input", "-o", "--/out"})
		assert.Nil(t, err)
		assert.Equal(t, Args{
			Help:              false,
			Filename:          "./input",
			Out:               "--/out",
			Count:             10,
			FrobnicationIndex: 3,
			Version:           false,
		}, args)
	})
}
