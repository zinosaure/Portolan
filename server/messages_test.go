package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every message the phone or the page can show has its French.
func TestMessages(t *testing.T) {
	message := regexp.MustCompile(`(?:permanent|errors\.New)\("([^"]+)"|fmt\.Errorf\("([^"]+)"|\{\{t "([^"]+)"\}\}`)
	verb := regexp.MustCompile(`%[.\d]*[a-z]`)
	files, _ := filepath.Glob("*.go")

	for _, file := range append(files, "page.html") {
		if strings.HasSuffix(file, "_test.go") || file == "confine.go" || file == "main.go" || file == "tools.go" || file == "pairing.go" || file == "cpace.go" || file == "socket.go" { // only for the log or the terminal
			continue
		}
		source, _ := os.ReadFile(file)

		for _, found := range message.FindAllStringSubmatch(string(source), -1) {
			text := verb.ReplaceAllString(found[1]+found[2]+found[3], "%s")
			if _, known := french[text]; !known && french[text+"%s"] == "" && text != "bad frame" && text != "too short" {
				t.Errorf("%s: %q has no French", file, text)
			}
		}
	}

	for text, want := range map[string]string{
		"": "", "not found": "introuvable", "something else": "something else",
		"connection lost: the site answers 503 Busy": "connexion perdue : le site répond 503 Busy",
		"the site refuses the file: 404 Not Found":   "le site refuse le fichier : 404 Not Found",
	} {
		if got := translate("fr", text); got != want {
			t.Errorf("%q: %q", text, got)
		}

		if translate("de", text) != text {
			t.Errorf("%q translated", text)
		}
	}
}
