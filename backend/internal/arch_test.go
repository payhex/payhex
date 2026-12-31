package internal_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func backendRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Dir(wd)
}

func TestUnidirectionalDependenciesAndZeroGatewayConcurrency(t *testing.T) {
	root := backendRoot(t)
	internalDir := filepath.Join(root, "internal")
	const modPrefix = "github.com/payhex/payhex/backend/internal/"

	fset := token.NewFileSet()
	err := filepath.WalkDir(internalDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(internalDir, path)
		pkgTop := strings.Split(filepath.ToSlash(rel), "/")[0]

		file, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			t.Fatalf("parse %s: %v", rel, parseErr)
		}

		for _, imp := range file.Imports {
			impPath := strings.Trim(imp.Path.Value, `"`)

			// 1. Only cmd/payhex (and adapter/* sharing adapter/httpx) may import internal/adapter/*
			if strings.HasPrefix(impPath, modPrefix+"adapter/") && pkgTop != "adapter" {
				t.Errorf("ARCH VIOLATION (%s): package %q must not import %q", rel, pkgTop, impPath)
			}

			// 2. go-ethereum is strictly isolated inside internal/adapter/evm
			if strings.HasPrefix(impPath, "github.com/ethereum/go-ethereum") && !strings.HasPrefix(filepath.ToSlash(rel), "adapter/evm/") {
				t.Errorf("ARCH VIOLATION (%s): go-ethereum may only be imported inside internal/adapter/evm, got %q", rel, impPath)
			}

			// 3. httpapi MUST NEVER import internal/store directly
			if pkgTop == "httpapi" && impPath == modPrefix+"store" {
				t.Errorf("ARCH VIOLATION (%s): httpapi must not import internal/store directly", rel)
			}

			// 4. kit leaf package has zero internal dependencies
			if pkgTop == "kit" && strings.HasPrefix(impPath, modPrefix) {
				t.Errorf("ARCH VIOLATION (%s): kit leaf package must have zero internal imports, got %q", rel, impPath)
			}

			// 5. store may only import internal/kit (plus migrations)
			if pkgTop == "store" && strings.HasPrefix(impPath, modPrefix) && impPath != modPrefix+"kit" {
				t.Errorf("ARCH VIOLATION (%s): store may only import internal/kit, got %q", rel, impPath)
			}

			// 6. adapter/* must never import store, httpapi, or worker
			if pkgTop == "adapter" {
				for _, banned := range []string{modPrefix + "store", modPrefix + "httpapi", modPrefix + "worker"} {
					if impPath == banned {
						t.Errorf("ARCH VIOLATION (%s): adapter must not import %q", rel, impPath)
					}
				}
			}

			// 7. gateway: purely synchronous domain logic — zero httpapi, worker, adapter, net/http, sync
			if pkgTop == "gateway" {
				if impPath == modPrefix+"httpapi" || impPath == modPrefix+"worker" || strings.HasPrefix(impPath, modPrefix+"adapter/") {
					t.Errorf("ARCH VIOLATION (%s): gateway must not import %q", rel, impPath)
				}
				for _, banned := range []string{"net/http", "sync", "golang.org/x/sync"} {
					if impPath == banned || strings.HasPrefix(impPath, banned+"/") {
						t.Errorf("ARCH VIOLATION (%s): gateway must not import %q", rel, impPath)
					}
				}
			}
		}

		ast.Inspect(file, func(n ast.Node) bool {
			// Zero concurrency primitives in gateway
			if pkgTop == "gateway" {
				switch x := n.(type) {
				case *ast.GoStmt:
					t.Errorf("ARCH VIOLATION (%s): gateway forbids 'go' statement", rel)
				case *ast.ChanType:
					t.Errorf("ARCH VIOLATION (%s): gateway forbids channels", rel)
				case *ast.SelectStmt:
					t.Errorf("ARCH VIOLATION (%s): gateway forbids select statements", rel)
				case *ast.SelectorExpr:
					if id, ok := x.X.(*ast.Ident); ok && id.Name == "time" && x.Sel.Name == "After" {
						t.Errorf("ARCH VIOLATION (%s): gateway forbids time.After", rel)
					}
				}
			}
			// Zero floats anywhere in backend/internal
			if ident, ok := n.(*ast.Ident); ok && (ident.Name == "float32" || ident.Name == "float64") {
				t.Errorf("ARCH VIOLATION (%s): floating-point type %q is forbidden; use integer micro_usd or shopspring/decimal", rel, ident.Name)
			}
			// Strongly typed Huma response DTOs in httpapi
			if pkgTop == "httpapi" {
				if st, ok := n.(*ast.StructType); ok && st.Fields != nil {
					for _, field := range st.Fields.List {
						if id, ok := field.Type.(*ast.Ident); ok && id.Name == "any" {
							for _, name := range field.Names {
								if name.Name == "Body" || name.Name == "Data" {
									t.Errorf("ARCH VIOLATION (%s): API response field %q must be strongly typed (forbidden: any)", rel, name.Name)
								}
							}
						}
					}
				}
			}
			return true
		})

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestGoModAndSQLSchemaGuardrails(t *testing.T) {
	root := backendRoot(t)
	goMod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(goMod)
	for _, banned := range []string{
		"gorm.io/", "labstack/echo", "gin-gonic/", "go-resty/",
		"github.com/mattn/go-sqlite3", "github.com/go-co-op/gocron",
	} {
		if strings.Contains(text, banned) {
			t.Errorf("ARCH VIOLATION: go.mod contains forbidden dependency %q", banned)
		}
	}

	sqlRaw, err := os.ReadFile(filepath.Join(root, "migrations", "00001_init.sql"))
	if err != nil {
		t.Fatal(err)
	}
	lowSQL := strings.ToLower(string(sqlRaw))
	for _, bannedCol := range []string{
		"rpc_url", "goplus_", "executor_key", "safe_owner",
		"deployer_address", "registry_address", "evm_xpub", "derivation_index",
		"sweep_items", "needs_attention",
	} {
		if strings.Contains(lowSQL, bannedCol) {
			t.Errorf("ARCH VIOLATION [SQL_SCHEMA]: 00001_init.sql must not contain %q", bannedCol)
		}
	}
}

func TestFrontendIsolationBannedDepsAndCheckoutCopyGuardrails(t *testing.T) {
	repoRoot := filepath.Dir(backendRoot(t))
	webDir := filepath.Join(repoRoot, "web")
	if _, err := os.Stat(webDir); err != nil {
		t.Fatalf("expected web directory at %s: %v", webDir, err)
	}

	err := filepath.WalkDir(webDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "node_modules" {
			return filepath.SkipDir
		}
		if d.IsDir() || d.Name() != "package.json" {
			return nil
		}
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if strings.Contains(string(raw), "@radix-ui/") {
			rel, _ := filepath.Rel(repoRoot, path)
			t.Errorf("ARCH VIOLATION (%s): @radix-ui/* is forbidden; use @base-ui/react", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	checkoutSrc := filepath.Join(webDir, "apps", "checkout", "src")
	forbiddenRefs := []string{"@payhex/admin", "@payhex/shared/admin", "/admin/v1"}
	forbiddenJargon := []string{
		"sqlite", "wal", "create2", "eip-1167", "fail-closed",
		"quorum", "kyt", "goplus", "chainalysis", "huma", "modernc",
	}
	jargonPatterns := make(map[string]*regexp.Regexp, len(forbiddenJargon))
	for _, term := range forbiddenJargon {
		jargonPatterns[term] = regexp.MustCompile(`(?i)(^|[^a-z0-9])` + regexp.QuoteMeta(term) + `($|[^a-z0-9])`)
	}
	err = filepath.WalkDir(checkoutSrc, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		text := string(raw)
		rel, _ := filepath.Rel(repoRoot, path)
		for _, ref := range forbiddenRefs {
			if strings.Contains(text, ref) {
				t.Errorf("ARCH VIOLATION (%s): public checkout must never reference %q", rel, ref)
			}
		}
		for _, term := range forbiddenJargon {
			if jargonPatterns[term].MatchString(text) {
				t.Errorf("ARCH VIOLATION (%s): public checkout copy/source must not expose internal term %q", rel, term)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
