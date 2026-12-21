package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// TROUBLESHOOTING.md quotes messages as `### `message`` headings, with <...> for the parts that
// change. This test fails when the literal text of a heading no longer appears in core's code, so
// the page cannot keep a message that was renamed or removed.

var (
	troubleshootingHeading = regexp.MustCompile("(?m)^### `(.+)`$")
	troubleshootingHole    = regexp.MustCompile(`<[^>]+>`)
)

// codeStrings returns every string literal in core's non-test Go files, unquoted, so a message
// written as "fixture entry %d: \"xdr\" is required" is found as `fixture entry %d: "xdr" is required`.
func codeStrings(t *testing.T) string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if s, err := strconv.Unquote(lit.Value); err == nil {
					b.WriteString(s)
					b.WriteString("\n")
				}
			}
			return true
		})
	}
	return b.String()
}

// formatVerb matches a fmt verb such as %s, %q, %d or %.2f in a code literal.
var formatVerb = regexp.MustCompile(`%[-+# 0-9.*]*[a-zA-Z]`)

// hole stands for a <...> placeholder of a heading while the heading is split.
const hole = "\x00"

func lowerFirst(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	if size == 0 {
		return s
	}
	return string(unicode.ToLower(r)) + s[size:]
}

// normalize drops what core adds when it prints a message: a capital first letter, a final period
// and the quotes that %q puts around a value.
func normalize(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, ".")
	return lowerFirst(strings.Trim(s, `"`))
}

// literalPatterns turns each code literal into patterns, one per part between ": " (where one
// wrapped error joins the next), in which every format verb matches any text. A part that is only
// verbs and punctuation is left out, since it would match anything.
func literalPatterns(code string) []*regexp.Regexp {
	var patterns []*regexp.Regexp
	for _, literal := range strings.Split(code, "\n") {
		for _, part := range strings.Split(literal, ": ") {
			part = normalize(part)
			if len(regexp.MustCompile(`[A-Za-z]`).FindAllString(formatVerb.ReplaceAllString(part, ""), -1)) < 3 {
				continue
			}
			var b strings.Builder
			b.WriteString("^")
			last := 0
			for _, loc := range formatVerb.FindAllStringIndex(part, -1) {
				b.WriteString(regexp.QuoteMeta(part[last:loc[0]]))
				b.WriteString(".*")
				last = loc[1]
			}
			b.WriteString(regexp.QuoteMeta(part[last:]))
			b.WriteString("$")
			if p, err := regexp.Compile(b.String()); err == nil {
				patterns = append(patterns, p)
			}
		}
	}
	return patterns
}

// pieceInCode reports whether one part of a heading (between ": ") is in the code: it matches a
// literal's part in full, with format verbs standing for the varying text, or its fixed text
// between placeholders appears literally (for messages built by joining strings).
func pieceInCode(piece, code string, patterns []*regexp.Regexp) bool {
	text := normalize(strings.ReplaceAll(piece, hole, "x"))
	for _, p := range patterns {
		if p.MatchString(text) {
			return true
		}
	}
	for _, chunk := range strings.Split(piece, hole) {
		chunk = strings.Trim(strings.TrimSuffix(strings.TrimSpace(chunk), "."), `" `)
		if len(chunk) >= 3 && !strings.Contains(code, chunk) && !strings.Contains(code, lowerFirst(chunk)) {
			return false
		}
	}
	return strings.Trim(strings.ReplaceAll(piece, hole, ""), `" .`) != ""
}

func checkTroubleshooting(page, code string) (entries int, missing []string) {
	patterns := literalPatterns(code)
	for _, m := range troubleshootingHeading.FindAllStringSubmatch(page, -1) {
		entries++
		for _, piece := range strings.Split(troubleshootingHole.ReplaceAllString(m[1], hole), ": ") {
			if strings.Trim(strings.ReplaceAll(piece, hole, ""), `" .`) == "" {
				continue // only a placeholder, such as <OS message>
			}
			if !pieceInCode(piece, code, patterns) {
				missing = append(missing, strconv.Quote(strings.ReplaceAll(piece, hole, "<...>"))+" (from "+m[1]+")")
			}
		}
	}
	return entries, missing
}

func TestTroubleshootingMessagesExist(t *testing.T) {
	page, err := os.ReadFile("TROUBLESHOOTING.md")
	if err != nil {
		t.Fatal(err)
	}
	entries, missing := checkTroubleshooting(string(page), codeStrings(t))
	// A heading format the regexp does not match would otherwise check nothing and pass.
	if entries < 20 {
		t.Fatalf("found %d message headings in TROUBLESHOOTING.md, expected at least 20; is the heading format still ### `message`?", entries)
	}
	for _, m := range missing {
		t.Errorf("TROUBLESHOOTING.md quotes text that is not in the code: %s", m)
	}
}

// The check must notice a message that drifted from the code.
func TestTroubleshootingCatchesATypo(t *testing.T) {
	code := codeStrings(t)
	page := "### `Must provide either --new or --fixture.`\n### `Provide only one of --new or --fixtrue.`\n"
	entries, missing := checkTroubleshooting(page, code)
	if entries != 2 || len(missing) != 1 || !strings.Contains(missing[0], "fixtrue") {
		t.Fatalf("checkTroubleshooting(page with one typo) = %d entries, missing %q; want 2 entries and the typo reported", entries, missing)
	}
}
