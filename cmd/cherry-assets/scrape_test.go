package main

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestScrapeTakesOnlyWholeItems: what a CDN scrape may add beside the archive roots' items (scrapeObjects).
func TestScrapeTakesOnlyWholeItems(t *testing.T) {
	const png = "\x89PNG\r\n\x1a\n....IENDcrc!"
	const page = "<!--P2P_WARNING-->.<!doctype html><title>NO P2P TRAFFIC</title>"
	const two = "0;0;0;0;0;1;0_0.png;1;1_0.png;"
	const animated = "0;1;0;0;0;1;0_0.png;spin.aniproj;"
	const ani = `<png path="./star.png" />`
	root, dev := t.TempDir(), t.TempDir()
	put := func(base, rel, body string) string {
		t.Helper()
		p := filepath.Join(base, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	item := func(id string, files map[string]string) {
		for name, body := range files {
			put(root, "human ava/any/"+id+"/"+name, body)
		}
	}
	var served []*object
	serve := func(ref, name, body string) {
		served = append(served, &object{key: "static/item/" + ref + "/" + name, path: put(dev, ref+"/"+name, body)})
	}

	item("225100001", map[string]string{artsitemName: animated, "0_0.png": png, "lpitem.aniproj": ani, "spin.aniproj": ani, "star.png": png}) // whole
	item("224400001", map[string]string{artsitemName: two, "0_0.png": png, "1_0.png": png, "dp.png": page})                                   // whole, only the preview is a web page
	item("225000001", map[string]string{artsitemName: two, "0_0.png": png})                                                                   // lost 1_0.png
	item("225000002", map[string]string{artsitemName: two, "0_0.png": png, "1_0.png": page})                                                  // a web page as a part
	item("225000003", map[string]string{artsitemName: page, "0_0.png": png})                                                                  // a web page as the artsitem
	item("225000004", map[string]string{artsitemName: two, "0_0.png": png, "1_0.png": png[:12]})                                              // a cut picture
	item("225100002", map[string]string{artsitemName: animated, "0_0.png": png, "spin.aniproj": ani})                                         // no star.png
	item("225100003", map[string]string{artsitemName: "0;0;0;0;3;1;9;9;1;0_0.png;", "0_0.png": png})                                          // dyeable, no mask
	if err := os.MkdirAll(filepath.Join(root, "human ava", "any", "225300001"), 0o755); err != nil {                                          // nothing scraped
		t.Fatal(err)
	}
	put(root, "human ava/banner/145/_main.png", png) // not an item
	put(root, "banners/1000_en/1.png", png)
	// Served items: one with art gains its preview but not an animation without its picture, one without art is healed,
	// one of another revision is left alone (a CRLF difference is not another revision).
	serve("dress/225100004", artsitemName, "0;1;0;0;0;1;0_0.png;\r\n")
	serve("dress/225100004", "0_0.png", "SERVED")
	item("225100004", map[string]string{artsitemName: "0;1;0;0;0;1;0_0.png;\n", "0_0.png": png, "dp.png": png, "lpitem.aniproj": ani})
	serve("custom/224400002", "dp.png", "SERVED")
	item("224400002", map[string]string{artsitemName: two, "0_0.png": png, "1_0.png": png, "dp.png": png})
	serve("dress/225100005", artsitemName, "0;0;0;0;0;1;0_0.png;")
	serve("dress/225100005", "0_0.png", "SERVED")
	item("225100005", map[string]string{artsitemName: two, "0_0.png": png, "1_0.png": png, "dp.png": png})

	objs, skipped, err := scrapeObjects(root, served)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, o := range objs {
		got = append(got, strings.TrimPrefix(o.key, "static/item/"))
	}
	want := []string{
		"custom/224400001/0_0.png", "custom/224400001/" + artsitemName, "custom/224400001/1_0.png",
		"custom/224400002/0_0.png", "custom/224400002/" + artsitemName, "custom/224400002/1_0.png",
		"dress/225100001/0_0.png", "dress/225100001/" + artsitemName, "dress/225100001/225100001.aniproj",
		"dress/225100001/225100001_spin.aniproj", "dress/225100001/star.png",
		"dress/225100004/dp.png",
	}
	if !slices.Equal(got, want) {
		t.Errorf("added\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if skipped["incomplete"] != 6 || skipped["another revision"] != 1 || skipped["empty folder"] != 1 {
		t.Errorf("skipped %v, want 6 incomplete, 1 of another revision and 1 empty folder", skipped)
	}
	for _, o := range objs {
		if fi, err := os.Stat(o.path); err != nil || fi.Size() != o.size {
			t.Errorf("%s: size %d, file %v (%v)", path.Base(o.key), o.size, fi, err)
		}
	}
}
