package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestCopyleftLeavesNoChoice: a dependency is refused only when every
// license it may be taken under is the GPL, the LGPL or the AGPL.
func TestCopyleftLeavesNoChoice(t *testing.T) {
	for expression, want := range map[string]bool{
		"MIT": false, "MPL-2.0": false, "(MIT OR CC0-1.0)": false, "MIT OR GPL-3.0": false, "": false,
		"GPL-2.0": true, "LGPL-2.1-or-later": true, "AGPL-3.0": true, "GPL-3.0 OR AGPL-3.0": true, "MIT AND GPL-3.0": true, "BSD-3-Clause AND LGPL": true,
	} {
		if got := copyleft(expression); got != want {
			t.Errorf("copyleft(%q) = %v, want %v", expression, got, want)
		}
	}
}

// TestLicenseOfReadsTheText: a license file is told by its words; the MPL,
// which names the GPL in its own text, is not taken for it.
func TestLicenseOfReadsTheText(t *testing.T) {
	for text, want := range map[string]string{
		"Permission is hereby granted, free of charge, to any person":                                         "MIT",
		"Mozilla Public License Version 2.0 ... means either the GNU General Public License, Version 2.0":     "MPL-2.0",
		"GNU GENERAL PUBLIC LICENSE\nVersion 3, 29 June 2007":                                                 "GPL",
		"GNU LESSER GENERAL PUBLIC LICENSE":                                                                   "LGPL",
		"Redistribution and use in source and binary forms ... Neither the name of Google Inc. nor the names": "BSD-3-Clause",
		"Something else entirely": "",
	} {
		if got := licenseOf([]licenseFile{{name: "LICENSE", text: text}}); got != want {
			t.Errorf("licenseOf(%.40q) = %q, want %q", text, got, want)
		}
	}
}

// TestTheDesktopAppBundlesWhatItsCodeImports: the packages the desktop
// app's own code imports, not its tests' nor its types', and what those
// depend on, found as pnpm lays them out, with their licenses.
func TestTheDesktopAppBundlesWhatItsCodeImports(t *testing.T) {
	root := t.TempDir()
	write := func(path, text string) {
		t.Helper()
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("src/main/edits.ts", "import { createTwoFilesPatch } from \"diff\";\nimport { app } from \"electron\";\nimport { join } from \"node:path\";\nimport { mine } from \"@/main/mine\";\nimport type { Thing } from \"typed-only\";\n")
	write("src/pages/page.ts", "export { parse } from \"@scope/parser/lib\";\n")
	write("src/main/edits.test.ts", "import { it } from \"vitest\";\n")
	store := "node_modules/.pnpm/"
	write(store+"diff@9.0.0/node_modules/diff/package.json", `{"name": "diff", "version": "9.0.0", "license": "BSD-3-Clause"}`)
	write(store+"diff@9.0.0/node_modules/diff/LICENSE", "Redistribution and use in source and binary forms ... Neither the name")
	write(store+"@scope+parser@1.2.0/node_modules/@scope/parser/package.json", `{"name": "@scope/parser", "version": "1.2.0", "license": "MIT", "dependencies": {"tiny": "^2"}}`)
	write(store+"@scope+parser@1.2.0/node_modules/@scope/parser/LICENSE.md", "Permission is hereby granted, free of charge")
	write(store+"tiny@2.0.1/node_modules/tiny/package.json", `{"name": "tiny", "version": "2.0.1", "license": "ISC"}`)
	for link, target := range map[string]string{
		"node_modules/diff":                             store + "diff@9.0.0/node_modules/diff",
		"node_modules/@scope/parser":                    store + "@scope+parser@1.2.0/node_modules/@scope/parser",
		store + "@scope+parser@1.2.0/node_modules/tiny": store + "tiny@2.0.1/node_modules/tiny",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, link)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(root, target), filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := bundledPackages(root)
	if err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, d := range got {
		said = append(said, fmt.Sprintf("%s %s %s %d", d.name, d.version, d.license, len(d.texts)))
	}
	if want := []string{"@scope/parser 1.2.0 MIT 1", "diff 9.0.0 BSD-3-Clause 1", "tiny 2.0.1 ISC 0"}; !slices.Equal(said, want) {
		t.Fatalf("bundled: %q, want %q", said, want)
	}
}

// TestTheDesktopNoticesSayWhatIsBundled: the desktop app's notices name
// the packages its code bundles under a heading, and when it bundles none
// say so in a sentence, with no empty list.
func TestTheDesktopNoticesSayWhatIsBundled(t *testing.T) {
	none := renderDesktop(nil)
	if !strings.Contains(none, "Its own code\nbundles no one else's packages.") || strings.Contains(none, "which follow") || strings.Contains(none, "PACKAGES BUNDLED") {
		t.Errorf("with nothing bundled the notices say:\n%s", none)
	}
	some := renderDesktop([]dependency{{name: "diff", version: "9.0.0", license: "BSD-3-Clause", texts: []licenseFile{{name: "LICENSE", text: "Redistribution"}}}})
	for _, want := range []string{"bundles the work of others, under their own licenses, which follow", "PACKAGES BUNDLED INTO THE APP'S CODE", "diff 9.0.0: BSD-3-Clause", "Redistribution"} {
		if !strings.Contains(some, want) {
			t.Errorf("with diff bundled the notices do not say %q:\n%s", want, some)
		}
	}
}
