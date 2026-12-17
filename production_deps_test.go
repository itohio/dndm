package dndm

import (
	"os/exec"
	"strings"
	"testing"
)

// TestProductionPackagesDoNotImportTestify keeps test doubles out of the
// packages a board build links. A mockery mock in a non-test file drags
// testify (and through it net/http, TLS, reflection) into every firmware
// image that imports dndm, ~100 KB flash and ~50 KB RAM on a TinyGo target.
// Mocks live in *_test.go files of the package they mock.
//
// testutil is a helper for tests and is allowed to use testify, as long as no
// other non-test package imports it.
//
// The check walks the import graph of every non-test package in the module
// (`go list -deps` excludes _test.go files) and names each edge that reaches
// testify, so a failure shows who imports it.
func TestProductionPackagesDoNotImportTestify(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps",
		"-f", "{{.ImportPath}} {{join .Imports \" \"}}", "./...").CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps ./...: %v\n%s", err, out)
	}
	const (
		testify  = "github.com/stretchr/testify"
		testutil = "github.com/itohio/dndm/testutil"
	)
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Fields(line)
		importer, imports := fields[0], fields[1:]
		if strings.HasPrefix(importer, testify) || importer == testutil {
			continue
		}
		for _, imp := range imports {
			if imp == testutil {
				t.Errorf("non-test package %s imports the test helper %s", importer, imp)
			}
			if strings.HasPrefix(imp, testify) {
				t.Errorf("non-test package %s imports %s: move its mock into a _test.go file", importer, imp)
			}
		}
	}
}

// TestDefaultBuildDoesNotLinkSlog keeps logging opt-in. dndm takes its logger as
// the small dndm.Logger interface, and a program that wants log/slog imports
// dndm/log/slogadapter, the one place allowed to. Anything else importing
// log/slog drags it (and encoding/json, reflection and unicode tables) into
// every board image, ~260 KB flash and 23 KB RAM on a TinyGo target.
//
// Programs under examples/ are applications, not library code, and may import it.
//
// Two checks: no library package imports log/slog directly, and the packages a
// firmware imports (the root, the transports and the endpoints) have no
// log/slog anywhere in their dependency closure, so a failure names the chain.
func TestDefaultBuildDoesNotLinkSlog(t *testing.T) {
	const (
		slog    = "log/slog"
		module  = "github.com/itohio/dndm"
		adapter = module + "/log/slogadapter"
	)
	out, err := exec.Command("go", "list", "-deps",
		"-f", "{{.ImportPath}} {{join .Imports \" \"}}", "./...").CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps ./...: %v\n%s", err, out)
	}
	imports := map[string][]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Fields(line)
		imports[fields[0]] = fields[1:]
	}
	for importer, imps := range imports {
		if importer == adapter || strings.HasPrefix(importer, module+"/examples") {
			continue
		}
		for _, imp := range imps {
			if imp == slog && strings.HasPrefix(importer, module) {
				t.Errorf("library package %s imports %s: take a dndm.Logger instead", importer, imp)
			}
		}
	}

	for _, root := range []string{
		module,
		module + "/network",
		module + "/network/serial",
		module + "/network/stream",
		module + "/endpoint/remote",
		module + "/x/bus",
	} {
		if chain := chainTo(imports, root, slog); chain != nil {
			t.Errorf("%s links %s: %s", root, slog, strings.Join(chain, " -> "))
		}
	}
}

// chainTo returns the import chain from root to target, or nil if root does not
// reach target.
func chainTo(imports map[string][]string, root, target string) []string {
	prev := map[string]string{}
	queue := []string{root}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, imp := range imports[cur] {
			if _, seen := prev[imp]; seen || imp == root {
				continue
			}
			prev[imp] = cur
			if imp == target {
				chain := []string{imp}
				for p := cur; p != root; p = prev[p] {
					chain = append([]string{p}, chain...)
				}
				return append([]string{root}, chain...)
			}
			queue = append(queue, imp)
		}
	}
	return nil
}

// TestDefaultBuildDoesNotLinkSHA1 keeps hashing opt-in. A hashed route id is a wire
// string, so peers must share one hasher, but no default is needed: the hasher is
// handed to NewHashedRoute, and a program that wants sha1 imports
// dndm/hash/sha1route. Nothing a firmware imports may reach crypto/sha1, which
// drags the crypto stack into every board image.
func TestDefaultBuildDoesNotLinkSHA1(t *testing.T) {
	const (
		sha1   = "crypto/sha1"
		module = "github.com/itohio/dndm"
	)
	out, err := exec.Command("go", "list", "-deps",
		"-f", "{{.ImportPath}} {{join .Imports \" \"}}", "./...").CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps ./...: %v\n%s", err, out)
	}
	imports := map[string][]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Fields(line)
		imports[fields[0]] = fields[1:]
	}
	for _, root := range []string{
		module,
		module + "/network",
		module + "/network/serial",
		module + "/network/stream",
		module + "/endpoint/remote",
		module + "/x/bus",
	} {
		if chain := chainTo(imports, root, sha1); chain != nil {
			t.Errorf("%s links %s: %s", root, sha1, strings.Join(chain, " -> "))
		}
	}
}
