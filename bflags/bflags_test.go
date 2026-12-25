package bflags

import (
	"bytes"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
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

func TestWrapWriter(t *testing.T) {
	t.Run("simple text", func(t *testing.T) {
		var out bytes.Buffer
		w := newWrapWriter(&out, 16)
		w.Write(4, "The quick brown fox jumps over the lazy dog")
		assert.Equal(t, `The quick brown
    fox jumps
    over the
    lazy dog`, out.String())
	})
	t.Run("whitespace", func(t *testing.T) {
		var out bytes.Buffer
		w := newWrapWriter(&out, 16)
		w.Write(4, "foo  bar\tbaz                beep\t\tboop")
		assert.Equal(t, `foo  bar    baz
    beep
    boop`, out.String())
	})
	t.Run("newlines", func(t *testing.T) {
		var out bytes.Buffer
		w := newWrapWriter(&out, 16)
		w.Write(4, "foo\nbar\n\n456789abcdef\nbaz")
		assert.Equal(t, `foo
    bar
    
    456789abcdef
    baz`, out.String())
	})
}
