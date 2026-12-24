// Command declarations fails when a type, constant or variable follows a function.
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
)

func main() {
	if late(os.Stdout, os.Args[1:]) > 0 {
		os.Exit(1)
	}
}

// late reports each declaration below a file's first function and counts them.
func late(w io.Writer, paths []string) int {
	count := 0
	fset := token.NewFileSet()
	for _, path := range paths {
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			_, _ = fmt.Fprintf(w, "%s: %v\n", path, err)
			count++
			continue
		}
		seenFunc := false
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				seenFunc = true
			case *ast.GenDecl:
				if seenFunc && d.Tok != token.IMPORT {
					_, _ = fmt.Fprintf(w, "%s: %s declared after a function\n", fset.Position(d.Pos()), d.Tok)
					count++
				}
			}
		}
	}
	return count
}
