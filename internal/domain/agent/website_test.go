package agent

import "testing"

func TestAWebsiteFileCannotReachTheHostsConfiguration(t *testing.T) {
	for _, path := range []string{".herenow/proxy.json", "a/.herenow/proxy.json", "a/../.herenow/proxy.json", "./.herenow/proxy.json", "/.herenow/proxy.json", "%2eherenow/proxy.json", `a\.herenow\proxy.json`, "a//b.js", "index.html\n", ""} {
		if ValidWebsitePath(path) {
			t.Errorf("ValidWebsitePath(%q) = true", path)
		}
	}
	for _, path := range []string{"index.html", "css/style.min.css", "_app/a-1.js"} {
		if !ValidWebsitePath(path) {
			t.Errorf("ValidWebsitePath(%q) = false", path)
		}
	}
}
