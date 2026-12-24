// Package testrules quét mã nguồn test để chặn các mẫu làm treo test.
package testrules

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fatalMethods là các phương thức của testing.TB dừng parser của test hiện tại:
// gọi chúng trong transaction bỏ qua rollback và có thể treo pool.Close.
var fatalMethods = map[string]bool{
	"Fatal": true, "Fatalf": true, "FailNow": true,
	"Skip": true, "Skipf": true, "SkipNow": true,
}

// offendersIn trả về tập tên hàm cùng package "có gọi Fatal": trực tiếp gọi
// phương thức Fatal-family trên bất kỳ đối tượng nào, hoặc gọi một hàm
// offender khác. Tính tới điểm bất động (fixpoint) nên không cần biết tên
// biến t và qua được nhiều tầng helper.
func offendersIn(file *ast.File) map[string]bool {
	direct := map[string]bool{}
	calls := map[string]map[string]bool{}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		if fn.Recv != nil {
			continue // chỉ hàm tự do cùng package; method không tra được bằng tên trần
		}
		called := map[string]bool{}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch f := call.Fun.(type) {
			case *ast.SelectorExpr:
				if fatalMethods[f.Sel.Name] {
					direct[fn.Name.Name] = true
				}
			case *ast.Ident:
				called[f.Name] = true
			}
			return true
		})
		calls[fn.Name.Name] = called
	}
	offenders := map[string]bool{}
	for name := range direct {
		offenders[name] = true
	}
	for changed := true; changed; {
		changed = false
		for name, called := range calls {
			if offenders[name] {
				continue
			}
			for callee := range called {
				if offenders[callee] {
					offenders[name] = true
					changed = true
					break
				}
			}
		}
	}
	return offenders
}

// scanSource quét một nguồn (một package, có thể gồm nhiều file đã parse sẵn
// qua files) tìm lời gọi Fatal-family trong thân của closure truyền vào
// phương thức Do hai tham số. Trả về danh sách "file:dòng" đã sắp xếp.
// Nhận danh sách file để quét được cả package nhiều file: offenders tính
// theo tên hàm trong toàn package.
func scanSource(fset *token.FileSet, files map[string]*ast.File) []string {
	// Gộp offenders của mọi file trong package.
	allOffenders := map[string]bool{}
	for _, f := range files {
		for name := range offendersIn(f) {
			allOffenders[name] = true
		}
	}
	var hits []string
	var fname string
	for path, f := range files {
		fname = path
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Do" || len(call.Args) != 2 {
				return true
			}
			lit, ok := call.Args[1].(*ast.FuncLit)
			if !ok {
				return true
			}
			// sync.Once.Do nhận một tham số rút gọn; Do hai tham số là UnitOfWork.Do.
			if isOnceDo(sel) {
				return true
			}
			ast.Inspect(lit.Body, func(inner ast.Node) bool {
				c, ok := inner.(*ast.CallExpr)
				if !ok {
					return true
				}
				pos := fset.Position(c.Pos())
				switch fun := c.Fun.(type) {
				case *ast.SelectorExpr:
					if fatalMethods[fun.Sel.Name] {
						hits = append(hits, fmt.Sprintf("%s:%d", fname, pos.Line))
					}
				case *ast.Ident:
					if allOffenders[fun.Name] {
						hits = append(hits, fmt.Sprintf("%s:%d", fname, pos.Line))
					}
				}
				return true
			})
			return true
		})
	}
	slices.Sort(hits)
	return hits
}

// isOnceDo cho biết selector có dạng sync.Once (hoặc *sync.Once) không: khi đó
// lời gọi là once.Do(fn) một tham số, không phải transaction. Do hai tham số
// dạng x.Do(ctx, fn) không rơi vào đây vì Once.Do chỉ có một tham số, nhưng
// giữ tường minh theo yêu cầu mẫu: once.Do không báo.
func isOnceDo(sel *ast.SelectorExpr) bool {
	// once.Do(...) có một tham số ở mọi vị trí hợp lệ của Once.Do; tường minh
	// qua nhận diện tên biến "once" không đáng tin. Nhận diện qua kiểu cú pháp
	// của đối tượng nhận: nếu X là SelectorExpr với truy cập .once hoặc tên
	// "once" thì bỏ qua. Trường hợp còn lại (u.Do) vẫn quét.
	if id, ok := sel.X.(*ast.Ident); ok && id.Name == "once" {
		return true
	}
	return false
}

// scanOne quét một đoạn nguồn đơn lẻ (mẫu nhỏ trong test), trả về các vị trí.
func scanOne(src string) ([]string, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "sample_test.go", src, 0)
	if err != nil {
		return nil, err
	}
	return scanSource(fset, map[string]*ast.File{"sample_test.go": f}), nil
}

// TestNoFatalInsideTransaction kiểm tra mẫu quét trên các đoạn nhỏ: gọi thẳng,
// gọi qua helper một và hai tầng, gọi sau khi Do trả về (không báo),
// sync.Once.Do (không báo).
func TestScanSourceSamples(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []string
	}{
		{
			name: "gọi thẳng Fatal trong closure",
			src: `package store_test
import ("context"; "testing")
func TestX(t *testing.T) {
	_ = u.Do(context.Background(), func(ctx context.Context) error {
		t.Fatal("x")
		return nil
	})
}`,
			want: []string{"sample_test.go:5"},
		},
		{
			name: "gọi Fatalf qua helper một tầng",
			src: `package store_test
import ("context"; "testing")
func wantErr(t *testing.T, err error) { if err != nil { t.Fatalf("x: %v", err) } }
func TestX(t *testing.T) {
	_ = u.Do(context.Background(), func(ctx context.Context) error {
		wantErr(t, nil)
		return nil
	})
}`,
			want: []string{"sample_test.go:6"},
		},
		{
			name: "gọi qua helper hai tầng",
			src: `package store_test
import ("context"; "testing")
func leaf(t *testing.T) { t.Fatal("x") }
func mid(t *testing.T) { leaf(t) }
func TestX(t *testing.T) {
	_ = u.Do(context.Background(), func(ctx context.Context) error {
		mid(t)
		return nil
	})
}`,
			want: []string{"sample_test.go:7"},
		},
		{
			name: "gọi sau khi Do trả về không báo",
			src: `package store_test
import ("context"; "testing")
func TestX(t *testing.T) {
	err := u.Do(context.Background(), func(ctx context.Context) error { return nil })
	if err != nil { t.Fatal(err) }
}`,
			want: nil,
		},
		{
			name: "sync.Once.Do không báo",
			src: `package store_test
import ("sync"; "testing")
func TestX(t *testing.T) {
	var once sync.Once
	once.Do(func() { t.Fatal("x") })
}`,
			want: nil,
		},
		{
			name: "Errorf trong closure không báo",
			src: `package store_test
import ("context"; "testing")
func TestX(t *testing.T) {
	_ = u.Do(context.Background(), func(ctx context.Context) error {
		t.Errorf("x")
		return nil
	})
}`,
			want: nil,
		},
		{
			name: "SkipNow trong closure báo",
			src: `package store_test
import ("context"; "testing")
func TestX(t *testing.T) {
	_ = u.Do(context.Background(), func(ctx context.Context) error {
		t.SkipNow()
		return nil
	})
}`,
			want: []string{"sample_test.go:5"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := scanOne(tc.src)
			if err != nil {
				t.Fatalf("parse mẫu: %v", err)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("scan = %v, muốn %v", got, tc.want)
			}
		})
	}
}

// TestNoFatalInsideTransaction quét mọi _test.go dưới src/backend và báo
// file:dòng của lời gọi Fatal-family nằm trong closure của Do.
// Root là ../../ tính từ thư mục package này (src/backend/tools/testrules -> src/backend).
func TestNoFatalInsideTransaction(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	var testFiles []string
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "node_modules" || d.Name() == ".git" || d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), "_test.go") {
			testFiles = append(testFiles, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(testFiles) == 0 {
		t.Fatal("không tìm thấy _test.go nào dưới src/backend")
	}
	// Gom theo thư mục (package): offenders tính trong toàn package.
	byDir := map[string][]string{}
	for _, p := range testFiles {
		byDir[filepath.Dir(p)] = append(byDir[filepath.Dir(p)], p)
	}
	dirs := make([]string, 0, len(byDir))
	for d := range byDir {
		dirs = append(dirs, d)
	}
	slices.Sort(dirs)
	for _, dir := range dirs {
		fset := token.NewFileSet()
		files := map[string]*ast.File{}
		for _, p := range byDir[dir] {
			src, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			f, err := parser.ParseFile(fset, p, src, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", p, err)
			}
			rel, _ := filepath.Rel(root, p)
			files[rel] = f
		}
		for _, hit := range scanSource(fset, files) {
			t.Errorf("%s: gọi Fatal trong transaction; đưa phép kiểm ra sau Do", hit)
		}
	}
}
