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
