package ingot2go

import (
	"go/token"

	"github.com/bvisness/ingot/utils"
)

// For reasons known only to the devil himself, Go's [token.FileSet] stores
// everything you would ever need to know about a file EXCEPT the actual
// contents of the file, thereby preventing you from printing reasonable error
// messages without extra data. So we wrap up its functionality in our own
// type.
type FileSet struct {
	fset    *token.FileSet
	Sources map[*token.File][]byte
}

func NewFileSet() *FileSet {
	return &FileSet{
		fset:    token.NewFileSet(),
		Sources: make(map[*token.File][]byte),
	}
}

func (s *FileSet) AddFile(filename string, src []byte) *token.File {
	file := s.fset.AddFile(filename, s.fset.Base(), len(src))
	file.SetLinesForContent(src)
	s.Sources[file] = src
	return file
}

func (s *FileSet) File(p token.Pos) (f *token.File) {
	utils.Assert(p != token.NoPos)
	return s.fset.File(p)
}

func (s *FileSet) SourceForPos(p token.Pos) []byte {
	utils.Assert(p != token.NoPos)
	return s.Sources[s.fset.File(p)]
}

func (s *FileSet) OffsetInFile(p token.Pos) int {
	utils.Assert(p != token.NoPos)
	return s.fset.File(p).Offset(p)
}
