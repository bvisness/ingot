package wrapwriter

import (
	"fmt"
	"io"
	"strings"
)

// Writes to the output but wraps the output at `maxLineLength`. Will dispatch
// a fair number of intermediate writes, so consider buffering.
type Writer struct {
	w        io.Writer
	maxWidth int

	lineLength int
}

func NewWriter(w io.Writer, width int) *Writer {
	return &Writer{w: w, maxWidth: width}
}

func (w *Writer) Writef(indent int, s string, args ...any) (n int, err error) {
	return w.Write(indent, fmt.Sprintf(s, args...))
}

func (w *Writer) Write(indent int, s string) (n int, err error) {
	totalWritten := 0

	// Write raw characters to the output and maintains w.lineLength as it goes.
	wr := func(s string) error {
		for _, c := range s {
			switch c {
			case '\n':
				n, err := w.w.Write([]byte("\n"))
				totalWritten += n
				if err != nil {
					return err
				}
				w.lineLength = 0
			case '\t':
				n, err := w.w.Write([]byte("    "))
				totalWritten += n
				if err != nil {
					return err
				}
				w.lineLength += 4
			default:
				// TODO(ben): One write per char is pretty bad. We'll smooth over it
				// with a bytes.Buffer for now, but it should be possible to chunk
				// the writes whenever the data we write is identical to the source
				// string (so, everything but tab?)
				n, err := w.w.Write([]byte(string(c)))
				totalWritten += n
				if err != nil {
					return err
				}
				w.lineLength += charWidth(c)
			}
		}
		return err
	}

	// Emits a newline and indent.
	wrap := func() error {
		if err := wr("\n"); err != nil {
			return err
		}
		if err := wr(strings.Repeat(" ", indent)); err != nil {
			return err
		}
		return nil
	}

	// Repeatedly advance through any whitespace, then a word (non-whitespace),
	// wrap if necessary, then write (unconditionally). Indices ending in S are
	// in the string, whereas ending with L means in the line. Newlines always
	// trigger a wrap. Tabs are always four spaces because otherwise they ruin
	// everything.

	// TODO(ben): This is really all wrong because we iterate using utf-8 but
	// then do slices, which don't respect UTF-8. It will work for now as long
	// as we stick to ASCII but it's really no good at all and we need an
	// iteration scheme that both gives us codepoints and tracks byte offsets
	// for slicing. On the plus side, that will make it easier to do the chunking
	// mentioned in `wr`.

	notYetOutputtedS := 0
	nextWordStartS := -1
	inWord := false
	emitUpTo := func(i int) error {
		totalNextLen := w.outputWidth(s[notYetOutputtedS:i])
		if w.lineLength+totalNextLen > w.maxWidth {
			if err := wrap(); err != nil {
				return err
			}
			notYetOutputtedS = nextWordStartS // advance past whitespace
		}
		if err := wr(s[notYetOutputtedS:i]); err != nil {
			return err
		}
		notYetOutputtedS = i
		return nil
	}
	for i, c := range s {
		switch c {
		case ' ', '\t', '\n':
			// If not yet in a word, do nothing. Otherwise, this ends a word, so we
			// emit it (wrapping if necessary).
			if inWord {
				if err := emitUpTo(i); err != nil {
					return totalWritten, err
				}
				inWord = false
			}

			// And then, if we saw a newline, emit that too, regardless of whether or
			// not we emitted a word (or if it was preceded by spaces or whatever).
			if c == '\n' {
				if err := wrap(); err != nil {
					return totalWritten, err
				}
				notYetOutputtedS = i + 1
			}
		case '\f', '\r', '\v':
			// ignore entirely
		default:
			if !inWord {
				nextWordStartS = i
			}
			inWord = true
		}
	}
	if err := emitUpTo(len(s)); err != nil {
		return totalWritten, err
	}

	return totalWritten, nil
}

func (w *Writer) PadTo(col int) (n int, err error) {
	totalWritten := 0
	if col < w.lineLength {
		return 0, nil
	}
	numSpaces := col - w.lineLength
	for i := 0; i < numSpaces; i++ {
		n, err := w.Write(0, " ")
		totalWritten += n
		if err != nil {
			return totalWritten, err
		}
	}
	return totalWritten, nil
}

func (w *Writer) outputWidth(s string) int {
	n := 0
	for _, c := range s {
		n += charWidth(c)
	}
	return n
}

func charWidth(c rune) int {
	// TODO(ben): Emoji? Other two-wide Unicode chars? How do people detect that?
	switch c {
	case '\t':
		return 4
	default:
		return 1
	}
}
