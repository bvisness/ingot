package wrapwriter

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestWrapWriter(t *testing.T) {
	t.Run("simple text", func(t *testing.T) {
		var out bytes.Buffer
		w := NewWriter(&out, 16)
		w.Write(4, "The quick brown fox jumps over the lazy dog")
		assert.Equal(t, `The quick brown
    fox jumps
    over the
    lazy dog`, out.String())
	})
	t.Run("whitespace", func(t *testing.T) {
		var out bytes.Buffer
		w := NewWriter(&out, 16)
		w.Write(4, "foo  bar\tbaz                beep\t\tboop")
		assert.Equal(t, `foo  bar    baz
    beep
    boop`, out.String())
	})
	t.Run("newlines", func(t *testing.T) {
		var out bytes.Buffer
		w := NewWriter(&out, 16)
		w.Write(4, "foo\nbar\n\n456789abcdef\nbaz")
		assert.Equal(t, `foo
    bar
    
    456789abcdef
    baz`, out.String())
	})
}
