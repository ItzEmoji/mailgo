package web

import (
	"strings"
	"testing"

	"github.com/itzemoji/mailgo/internal/version"
)

func TestAboutPage(t *testing.T) {
	oldVersion, oldBuild := version.Version, version.Build
	t.Cleanup(func() { version.Version, version.Build = oldVersion, oldBuild })
	version.Version, version.Build = "1.2.3", "4567"

	b := newBrowser(t, newServer(t))
	b.setup()
	if _, body := b.get("/"); !strings.Contains(body, `href="/about"`) {
		t.Error("the navigation has no link to the About page")
	}
	_, body := b.get("/about")
	for _, want := range []string{"Cyril Dettling", "1.2.3", "4567"} {
		if !strings.Contains(body, want) {
			t.Errorf("the About page does not contain %q", want)
		}
	}
}
