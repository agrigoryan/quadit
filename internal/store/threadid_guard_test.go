package store_test

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/constant"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestThreadConditionsTakeThreadIDs: every value a condition on a
// thread_id column is given (store.Eq, Ne, In, NotIn, and the column
// ListIn and UpdateIn read by) has the type core.ThreadID, or is a slice
// of them. Eq takes any, so an owner's id passed for its thread's would
// compile, and find nothing. The non-test code of every package under
// internal is type-checked against the packages' export data.
func TestThreadConditionsTakeThreadIDs(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks the whole module")
	}
	cmd := exec.Command("go", "list", "-export", "-deps", "-json=ImportPath,Dir,GoFiles,Export,Standard", "github.com/agrigoryan/quadit/internal/...")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	type pkg struct {
		ImportPath, Dir, Export string
		GoFiles                 []string
		Standard                bool
	}
	exports := map[string]string{}
	var ours []pkg
	for dec := json.NewDecoder(bytes.NewReader(out)); ; {
		var p pkg
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		exports[p.ImportPath] = p.Export
		if strings.HasPrefix(p.ImportPath, "github.com/agrigoryan/quadit/internal/") {
			ours = append(ours, p)
		}
	}
	fset := token.NewFileSet()
	imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) { return os.Open(exports[path]) })
	checked := 0
	for _, p := range ours {
		var files []*ast.File
		for _, name := range p.GoFiles {
			f, err := parser.ParseFile(fset, filepath.Join(p.Dir, name), nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, f)
		}
		info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}}
		conf := types.Config{Importer: imp}
		if _, err := conf.Check(p.ImportPath, fset, files, info); err != nil {
			t.Fatalf("%s: %v", p.ImportPath, err)
		}
		for _, f := range files {
			ast.Inspect(f, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				col, val := threadCondition(call, info)
				if val == nil || col != "thread_id" {
					return true
				}
				checked++
				if typ := info.Types[val].Type; !isThreadID(typ) {
					t.Errorf("%s: a condition on thread_id is given %s, of type %v: give a core.ThreadID", fset.Position(val.Pos()), types.ExprString(val), typ)
				}
				return true
			})
		}
	}
	if checked < 50 {
		t.Errorf("only %d conditions on thread_id found: the guard no longer sees them", checked)
	}
}

// threadCondition is, of a call to one of the store's conditions on a
// column, the column (when a constant) and the value it is given.
func threadCondition(call *ast.CallExpr, info *types.Info) (string, ast.Expr) {
	fun := call.Fun
	if ix, ok := fun.(*ast.IndexListExpr); ok {
		fun = ix.X
	}
	if ix, ok := fun.(*ast.IndexExpr); ok {
		fun = ix.X
	}
	sel, ok := fun.(*ast.SelectorExpr)
	if !ok {
		return "", nil
	}
	obj := info.Uses[sel.Sel]
	if obj == nil || obj.Pkg() == nil || obj.Pkg().Path() != "github.com/agrigoryan/quadit/internal/store" {
		return "", nil
	}
	colArg := map[string]int{"Eq": 0, "Ne": 0, "In": 0, "NotIn": 0, "ListIn": 2, "UpdateIn": 4}[obj.Name()]
	if _, known := map[string]bool{"Eq": true, "Ne": true, "In": true, "NotIn": true, "ListIn": true, "UpdateIn": true}[obj.Name()]; !known || len(call.Args) <= colArg+1 {
		return "", nil
	}
	tv := info.Types[call.Args[colArg]]
	if tv.Value == nil || tv.Value.Kind() != constant.String {
		return "", nil
	}
	return constant.StringVal(tv.Value), call.Args[colArg+1]
}

// isThreadID says whether typ is core.ThreadID or a slice of it.
func isThreadID(typ types.Type) bool {
	if s, ok := typ.(*types.Slice); ok {
		typ = s.Elem()
	}
	named, ok := typ.(*types.Named)
	return ok && named.Obj().Name() == "ThreadID" && named.Obj().Pkg().Path() == "github.com/agrigoryan/quadit/internal/core"
}
