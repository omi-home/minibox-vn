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

// fatalMethods là các phương thức của testing.TB dừng goroutine của test hiện tại:
// gọi chúng trong transaction bỏ qua rollback và có thể treo pool.Close.
var fatalMethods = map[string]bool{
	"Fatal": true, "Fatalf": true, "FailNow": true,
	"Skip": true, "Skipf": true, "SkipNow": true,
}

// isFatalCall báo cáo lời gọi expr có dừng goroutine của test không: phương
// thức Fatal-family trên bất kỳ đối tượng nào, hoặc testwait.Until (gọi
// Fatalf khi hết giờ) nhận diện qua tên package để phân biệt với time.Until.
func isFatalCall(expr ast.Expr) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	if fatalMethods[sel.Sel.Name] {
		return true
	}
	if sel.Sel.Name != "Until" {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == "testwait"
}

// offendersInPackage gom mọi khai báo hàm và phương thức của cả package rồi
// tính một lần tập tên "có gọi Fatal": trực tiếp gọi Fatal-family (kể cả
// testwait.Until) trên bất kỳ đối tượng nào, gọi một điểm offender (tên trần
// hoặc selector .Method), hoặc gọi hàm chuyển tiếp closure vào Do. Việc gom
// cả package trước khi tính điểm bất động giúp thấy chuỗi helper đi qua
// nhiều file.
func offendersInPackage(files map[string]*ast.File) map[string]bool {
	calls := map[string]map[string]bool{}
	direct := map[string]bool{}
	for _, file := range files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			name := fn.Name.Name
			called := map[string]bool{}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				switch f := call.Fun.(type) {
				case *ast.SelectorExpr:
					if isFatalCall(call.Fun) {
						direct[name] = true
					}
					called[f.Sel.Name] = true
				case *ast.Ident:
					called[f.Name] = true
				}
				return true
			})
			if prev, exists := calls[name]; exists {
				for callee := range prev {
					called[callee] = true
				}
			}
			calls[name] = called
		}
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

// forwardsToDo trả về tập tên hàm cùng package chuyển tham số hàm của nó vào
// một lời gọi Do hai tham số (ví dụ attemptDo), kể cả qua hàm chuyển tiếp
// khác: nếu g truyền fn của nó vào attemptDo và attemptDo chuyển vào Do thì
// g cũng chuyển tiếp. Lặp tới điểm bất động.
func forwardsToDo(files map[string]*ast.File) map[string]bool {
	// edges: tên hàm -> tập tên hàm con mà nó gọi với một tham số là tham số
	// hàm của chính nó.
	edges := map[string]map[string]bool{}
	forwarders := map[string]bool{}
	for _, file := range files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			name := fn.Name.Name
			params := map[string]bool{}
			if fn.Type.Params != nil {
				for _, field := range fn.Type.Params.List {
					if _, isFunc := field.Type.(*ast.FuncType); isFunc {
						for _, ident := range field.Names {
							params[ident.Name] = true
						}
					}
				}
			}
			// Thứ tự duyệt file của bản đồ là không xác định: hàm trùng tên ở
			// hai file phải gộp cạnh rồi mới tính chuỗi, nếu không kết quả
			// phụ thuộc file nào được đọc sau.
			calledWithParam := map[string]bool{}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				// Direct: ?.Do(ctx, param)
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Do" && len(call.Args) == 2 {
					if id, ok := call.Args[1].(*ast.Ident); ok && params[id.Name] {
						forwarders[name] = true
					}
					return true
				}
				// Indirect: helper(..., param, ...)
				var callee string
				switch f := call.Fun.(type) {
				case *ast.Ident:
					callee = f.Name
				case *ast.SelectorExpr:
					callee = f.Sel.Name
				}
				if callee == "" {
					return true
				}
				for _, arg := range call.Args {
					if id, ok := arg.(*ast.Ident); ok && params[id.Name] {
						calledWithParam[callee] = true
						break
					}
				}
				return true
			})
			if prev, exists := edges[name]; exists {
				for callee := range prev {
					calledWithParam[callee] = true
				}
			}
			edges[name] = calledWithParam
		}
	}
	for changed := true; changed; {
		changed = false
		for name, callees := range edges {
			if forwarders[name] {
				continue
			}
			for callee := range callees {
				if forwarders[callee] {
					forwarders[name] = true
					changed = true
					break
				}
			}
		}
	}
	return forwarders
}

// fatalInClosure báo cáo các lời gọi Fatal-family và testwait.Until (trực
// tiếp hoặc qua điểm offender) bên trong thân closure lit, kèm dòng của lời
// gọi.
func fatalInClosure(lit *ast.FuncLit, fset *token.FileSet, offenders map[string]bool) []int {
	var lines []int
	ast.Inspect(lit.Body, func(inner ast.Node) bool {
		c, ok := inner.(*ast.CallExpr)
		if !ok {
			return true
		}
		pos := fset.Position(c.Pos())
		switch fun := c.Fun.(type) {
		case *ast.SelectorExpr:
			if isFatalCall(c.Fun) || offenders[fun.Sel.Name] {
				lines = append(lines, pos.Line)
			}
		case *ast.Ident:
			if offenders[fun.Name] {
				lines = append(lines, pos.Line)
			}
		}
		return true
	})
	return lines
}

// scanSource quét một package (nhiều file đã parse) tìm lời gọi Fatal-family
// trong thân của closure truyền vào phương thức Do hai tham số, hoặc truyền
// cho hàm cùng package chuyển tham số đó vào Do. Trả về "file:dòng" đã sắp xếp.
func scanSource(fset *token.FileSet, files map[string]*ast.File) []string {
	offenders := offendersInPackage(files)
	forwarders := forwardsToDo(files)
	var hits []string
	// Sắp xếp đường dẫn file để kết quả xác định.
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, path := range paths {
		f := files[path]
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			// Mẫu 1: ?.Do(_, funcLit)
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Do" && len(call.Args) == 2 {
				if lit, ok := call.Args[1].(*ast.FuncLit); ok {
					for _, line := range fatalInClosure(lit, fset, offenders) {
						hits = append(hits, fmt.Sprintf("%s:%d", path, line))
					}
				}
				return true
			}
			// Mẫu 2: helper(..., funcLit, ...) với helper chuyển tiếp vào Do.
			var callee string
			switch fun := call.Fun.(type) {
			case *ast.Ident:
				callee = fun.Name
			case *ast.SelectorExpr:
				callee = fun.Sel.Name
			}
			if callee == "" || !forwarders[callee] {
				return true
			}
			for _, arg := range call.Args {
				if lit, ok := arg.(*ast.FuncLit); ok {
					for _, line := range fatalInClosure(lit, fset, offenders) {
						hits = append(hits, fmt.Sprintf("%s:%d", path, line))
					}
				}
			}
			return true
		})
	}
	slices.Sort(hits)
	return hits
}

// scanSources quét các đoạn nguồn của một package (mỗi đoạn một file đặt tên
// theo khóa của bản đồ), dùng cho các mẫu nhỏ gộp nhiều file.
func scanSources(srcs map[string]string) ([]string, error) {
	fset := token.NewFileSet()
	files := map[string]*ast.File{}
	for name, src := range srcs {
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			return nil, err
		}
		files[name] = f
	}
	return scanSource(fset, files), nil
}

// scanOne quét một đoạn nguồn đơn lẻ (mẫu nhỏ một file).
func scanOne(src string) ([]string, error) {
	return scanSources(map[string]string{"sample_test.go": src})
}

// TestScanSourceSamples kiểm tra mẫu quét trên các đoạn nhỏ: gọi thẳng, gọi
// qua helper một và hai tầng, gọi sau khi Do trả về (không báo),
// sync.Once.Do (không báo), chuỗi helper qua hai file, closure truyền cho
// hàm chuyển tiếp (báo) và hàm không chuyển tiếp (không báo), testwait.Until
// gọi thẳng và qua helper (báo) và time.Until (không báo).
func TestScanSourceSamples(t *testing.T) {
	single := []struct {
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
			name: "gọi thẳng Fatalf trong closure",
			src: `package store_test
import ("context"; "testing")
func TestX(t *testing.T) {
	_ = u.Do(context.Background(), func(ctx context.Context) error {
		t.Fatalf("x")
		return nil
	})
}`,
			want: []string{"sample_test.go:5"},
		},
		{
			name: "gọi thẳng FailNow trong closure",
			src: `package store_test
import ("context"; "testing")
func TestX(t *testing.T) {
	_ = u.Do(context.Background(), func(ctx context.Context) error {
		t.FailNow()
		return nil
	})
}`,
			want: []string{"sample_test.go:5"},
		},
		{
			name: "gọi thẳng Skip trong closure",
			src: `package store_test
import ("context"; "testing")
func TestX(t *testing.T) {
	_ = u.Do(context.Background(), func(ctx context.Context) error {
		t.Skip("x")
		return nil
	})
}`,
			want: []string{"sample_test.go:5"},
		},
		{
			name: "gọi thẳng Skipf trong closure",
			src: `package store_test
import ("context"; "testing")
func TestX(t *testing.T) {
	_ = u.Do(context.Background(), func(ctx context.Context) error {
		t.Skipf("x")
		return nil
	})
}`,
			want: []string{"sample_test.go:5"},
		},
		{
			name: "gọi thẳng SkipNow trong closure",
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
			name: "gọi qua phương thức có Fatal",
			src: `package store_test
import ("context"; "testing")
type helper struct{}
func (helper) check(t *testing.T) { t.Fatal("x") }
func TestX(t *testing.T) {
	_ = u.Do(context.Background(), func(ctx context.Context) error {
		helper{}.check(t)
		return nil
	})
}`,
			want: []string{"sample_test.go:7"},
		},
		{
			name: "closure truyền cho hàm chuyển tiếp vào Do báo",
			src: `package store_test
import ("context"; "testing")
func attemptDo(t *testing.T, fn func(ctx context.Context) error) {
	t.Helper()
	if err := u.Do(context.Background(), fn); err != nil {
		t.Fatal(err)
	}
}
func TestX(t *testing.T) {
	attemptDo(t, func(ctx context.Context) error {
		t.Fatal("x")
		return nil
	})
}`,
			want: []string{"sample_test.go:11"},
		},
		{
			name: "closure truyền cho hàm không chuyển tiếp không báo",
			src: `package store_test
import ("context"; "testing")
func runOnly(t *testing.T, fn func(ctx context.Context) error) {
	_ = fn(context.Background())
}
func TestX(t *testing.T) {
	runOnly(t, func(ctx context.Context) error {
		t.Fatal("x")
		return nil
	})
}`,
			want: nil,
		},
		{
			name: "closure truyền cho hàm chuyển tiếp chuỗi báo",
			src: `package store_test
import ("context"; "testing")
func attemptDo(t *testing.T, fn func(ctx context.Context) error) {
	t.Helper()
	if err := u.Do(context.Background(), fn); err != nil {
		t.Fatal(err)
	}
}
func wrap(t *testing.T, fn func(ctx context.Context) error) { attemptDo(t, fn) }
func TestX(t *testing.T) {
	wrap(t, func(ctx context.Context) error {
		t.Fatal("x")
		return nil
	})
}`,
			want: []string{"sample_test.go:12"},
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
			name: "hàm chuyển tiếp là phương thức gọi thẳng báo",
			src: `package store_test
import ("context"; "testing")
type env struct{}
func (env) attemptDo(t *testing.T, fn func(ctx context.Context) error) {
	t.Helper()
	if err := u.Do(context.Background(), fn); err != nil {
		t.Fatal(err)
	}
}
func TestX(t *testing.T) {
	e := env{}
	e.attemptDo(t, func(ctx context.Context) error {
		t.Fatal("x")
		return nil
	})
}`,
			want: []string{"sample_test.go:13"},
		},
		{
			name: "hàm chuyển tiếp là phương thức gọi qua chuỗi báo",
			src: `package store_test
import ("context"; "testing")
type env struct{}
func (env) attemptDo(t *testing.T, fn func(ctx context.Context) error) {
	t.Helper()
	if err := u.Do(context.Background(), fn); err != nil {
		t.Fatal(err)
	}
}
func (env) wrap(t *testing.T, fn func(ctx context.Context) error) { env{}.attemptDo(t, fn) }
func TestX(t *testing.T) {
	e := env{}
	e.wrap(t, func(ctx context.Context) error {
		t.Fatal("x")
		return nil
	})
}`,
			want: []string{"sample_test.go:14"},
		},
		{
			name: "gọi thẳng testwait.Until trong closure",
			src: `package store_test
import ("context"; "testing"; "time"; "minibox/internal/testwait")
func TestX(t *testing.T) {
	_ = u.Do(context.Background(), func(ctx context.Context) error {
		testwait.Until(t, time.Second, "x", func() bool { return true })
		return nil
	})
}`,
			want: []string{"sample_test.go:5"},
		},
		{
			name: "gọi testwait.Until qua helper cùng package",
			src: `package store_test
import ("context"; "testing"; "time"; "minibox/internal/testwait")
func waitReady(t *testing.T) { testwait.Until(t, time.Second, "x", func() bool { return true }) }
func TestX(t *testing.T) {
	_ = u.Do(context.Background(), func(ctx context.Context) error {
		waitReady(t)
		return nil
	})
}`,
			want: []string{"sample_test.go:6"},
		},
		{
			name: "time.Until trong closure không báo",
			src: `package store_test
import ("context"; "testing"; "time")
func TestX(t *testing.T) {
	_ = u.Do(context.Background(), func(ctx context.Context) error {
		_ = time.Until(time.Now())
		return nil
	})
}`,
			want: nil,
		},
	}
	for _, tc := range single {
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
	multi := []struct {
		name string
		srcs map[string]string
		want []string
	}{
		{
			name: "chuỗi helper qua hai file",
			srcs: map[string]string{
				"a_test.go": `package store_test
import ("context"; "testing")
func mid(t *testing.T) { leaf(t) }
func TestX(t *testing.T) {
	_ = u.Do(context.Background(), func(ctx context.Context) error {
		mid(t)
		return nil
	})
}`,
				"b_test.go": `package store_test
import "testing"
func leaf(t *testing.T) { t.Fatal("x") }`,
			},
			want: []string{"a_test.go:6"},
		},
		{
			name: "hai phương thức trùng tên, một check gọi leaf Fatal với thứ tự check có leaf trước",
			srcs: map[string]string{
				"a_test.go": `package store_test
import ("context"; "testing")
func leaf(t *testing.T) { t.Fatal("x") }
type envA struct{}
func (envA) check(t *testing.T) { leaf(t) }
type envB struct{}
func (envB) check(t *testing.T) {}
func TestX(t *testing.T) {
	_ = u.Do(context.Background(), func(ctx context.Context) error {
		envB{}.check(t)
		return nil
	})
}`,
			},
			want: []string{"a_test.go:10"},
		},
		{
			name: "hai phương thức trùng tên, một wrap chuyển tiếp qua chuỗi với thứ tự wrap chuyển tiếp trước",
			srcs: map[string]string{
				"a_test.go": `package store_test
import ("context"; "testing")
func attemptDo(t *testing.T, fn func(ctx context.Context) error) {
	if err := u.Do(context.Background(), fn); err != nil {
		t.Fatal(err)
	}
}
type envA struct{}
func (envA) wrap(t *testing.T, fn func(ctx context.Context) error) { attemptDo(t, fn) }
type envB struct{}
func (envB) wrap(t *testing.T, fn func(ctx context.Context) error) {}
func TestX(t *testing.T) {
	e := envB{}
	e.wrap(t, func(ctx context.Context) error {
		t.Fatal("x")
		return nil
	})
}`,
			},
			want: []string{"a_test.go:15"},
		},
		{
			name: "hai phương thức trùng tên, một cái chuyển tiếp, thứ tự chuyển tiếp trước",
			srcs: map[string]string{
				"a_test.go": `package store_test
import ("context"; "testing")
type envA struct{}
func (envA) run(t *testing.T, fn func(ctx context.Context) error) {
	if err := u.Do(context.Background(), fn); err != nil {
		t.Fatal(err)
	}
}
func TestX(t *testing.T) {
	e := envA{}
	e.run(t, func(ctx context.Context) error {
		t.Fatal("x")
		return nil
	})
}`,
				"b_test.go": `package store_test
import ("context"; "testing")
type envB struct{}
func (envB) run(t *testing.T, fn func(ctx context.Context) error) {
	_ = fn(context.Background())
}`,
			},
			want: []string{"a_test.go:12"},
		},
		{
			name: "hai phương thức trùng tên, một cái chuyển tiếp, thứ tự chuyển tiếp sau",
			srcs: map[string]string{
				"a_test.go": `package store_test
import ("context"; "testing")
type envB struct{}
func (envB) run(t *testing.T, fn func(ctx context.Context) error) {
	_ = fn(context.Background())
}
func TestX(t *testing.T) {
	e := envB{}
	e.run(t, func(ctx context.Context) error {
		t.Fatal("x")
		return nil
	})
}`,
				"b_test.go": `package store_test
import ("context"; "testing")
type envA struct{}
func (envA) run(t *testing.T, fn func(ctx context.Context) error) {
	if err := u.Do(context.Background(), fn); err != nil {
		t.Fatal(err)
	}
}`,
			},
			want: []string{"a_test.go:10"},
		},
		{
			name: "hai phương thức trùng tên, một cái gọi Fatal, thứ tự Fatal trước",
			srcs: map[string]string{
				"a_test.go": `package store_test
import ("context"; "testing")
type envA struct{}
func (envA) check(t *testing.T) { t.Fatal("x") }
func TestX(t *testing.T) {
	_ = u.Do(context.Background(), func(ctx context.Context) error {
		envB{}.check(t)
		return nil
	})
}`,
				"b_test.go": `package store_test
import "testing"
type envB struct{}
func (envB) check(t *testing.T) {}`,
			},
			want: []string{"a_test.go:7"},
		},
		{
			name: "hai phương thức trùng tên, một cái gọi Fatal, thứ tự Fatal sau",
			srcs: map[string]string{
				"a_test.go": `package store_test
import ("context"; "testing")
type envB struct{}
func (envB) check(t *testing.T) {}
func TestX(t *testing.T) {
	_ = u.Do(context.Background(), func(ctx context.Context) error {
		envB{}.check(t)
		return nil
	})
}`,
				"b_test.go": `package store_test
import "testing"
type envA struct{}
func (envA) check(t *testing.T) { t.Fatal("x") }`,
			},
			want: []string{"a_test.go:7"},
		},
		{
			name: "hai phương thức trùng tên, check gọi leaf Fatal, thứ tự check rỗng trước",
			srcs: map[string]string{
				"a_test.go": `package store_test
import ("context"; "testing")
type envB struct{}
func (envB) check(t *testing.T) {}
func TestX(t *testing.T) {
	_ = u.Do(context.Background(), func(ctx context.Context) error {
		envB{}.check(t)
		return nil
	})
}`,
				"b_test.go": `package store_test
import "testing"
func leaf(t *testing.T) { t.Fatal("x") }
type envA struct{}
func (envA) check(t *testing.T) { leaf(t) }`,
			},
			want: []string{"a_test.go:7"},
		},
		{
			name: "hai phương thức trùng tên, check gọi leaf Fatal, thứ tự check gọi leaf trước",
			srcs: map[string]string{
				"a_test.go": `package store_test
import ("context"; "testing")
func leaf(t *testing.T) { t.Fatal("x") }
type envA struct{}
func (envA) check(t *testing.T) { leaf(t) }
func TestX(t *testing.T) {
	_ = u.Do(context.Background(), func(ctx context.Context) error {
		envA{}.check(t)
		return nil
	})
}`,
				"b_test.go": `package store_test
import "testing"
type envB struct{}
func (envB) check(t *testing.T) {}`,
			},
			want: []string{"a_test.go:8"},
		},
		{
			name: "hai phương thức trùng tên, wrap chuyển tiếp qua chuỗi, thứ tự wrap rỗng trước",
			srcs: map[string]string{
				"a_test.go": `package store_test
import ("context"; "testing")
type envB struct{}
func (envB) wrap(t *testing.T, fn func(ctx context.Context) error) {}
func TestX(t *testing.T) {
	e := envB{}
	e.wrap(t, func(ctx context.Context) error {
		t.Fatal("x")
		return nil
	})
}`,
				"b_test.go": `package store_test
import ("context"; "testing")
func attemptDo(t *testing.T, fn func(ctx context.Context) error) {
	if err := u.Do(context.Background(), fn); err != nil {
		t.Fatal(err)
	}
}
type envA struct{}
func (envA) wrap(t *testing.T, fn func(ctx context.Context) error) { attemptDo(t, fn) }`,
			},
			want: []string{"a_test.go:8"},
		},
		{
			name: "hai phương thức trùng tên, wrap chuyển tiếp qua chuỗi, thứ tự wrap chuyển tiếp trước",
			srcs: map[string]string{
				"a_test.go": `package store_test
import ("context"; "testing")
func attemptDo(t *testing.T, fn func(ctx context.Context) error) {
	if err := u.Do(context.Background(), fn); err != nil {
		t.Fatal(err)
	}
}
type envA struct{}
func (envA) wrap(t *testing.T, fn func(ctx context.Context) error) { attemptDo(t, fn) }
func TestX(t *testing.T) {
	e := envA{}
	e.wrap(t, func(ctx context.Context) error {
		t.Fatal("x")
		return nil
	})
}`,
				"b_test.go": `package store_test
import ("context"; "testing")
type envB struct{}
func (envB) wrap(t *testing.T, fn func(ctx context.Context) error) {}`,
			},
			want: []string{"a_test.go:13"},
		},
	}
	for _, tc := range multi {
		t.Run(tc.name, func(t *testing.T) {
			got, err := scanSources(tc.srcs)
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
