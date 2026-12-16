package webpublish

import (
	"encoding/json"
	"errors"
	"slices"
)

// Only names from this table can become published files or launch URLs.
var webThemes = map[string]struct {
	page   string
	assets []string
}{
	"classic": {page: "index.html"},
	"reader":  {page: "reader.html", assets: []string{"reader.css", "reader.js", "reader-chat.css", "reader-chat.js", "reader-flow.js", "reader-calendar.js"}},
	"gallery": {page: "gallery.html", assets: []string{"gallery.css", "gallery.js"}},
}

func normalizeThemes(themes []string) ([]string, error) {
	if len(themes) == 0 {
		return nil, errors.New("请至少选择一种网页主题")
	}
	out := make([]string, 0, len(webThemes))
	for _, name := range themes {
		if _, ok := webThemes[name]; !ok {
			return nil, errors.New("网页主题无效，请重新选择")
		}
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out, nil
}

func hasAddress(endpoints []Endpoint, themes []string, address string) bool {
	for _, endpoint := range endpoints {
		if endpoint.URL == "" {
			continue
		}
		if address == endpoint.URL {
			return true
		}
		for _, name := range themes {
			if theme, ok := webThemes[name]; ok && address == endpoint.URL+theme.page {
				return true
			}
		}
	}
	return false
}

type themeRoutes struct {
	files  map[string]string
	script []byte
}

func routesForThemes(themes []string) themeRoutes {
	if themes == nil {
		themes = []string{"classic"}
	}
	names, err := normalizeThemes(themes)
	if err != nil {
		return themeRoutes{}
	}
	files := map[string]string{"/": webThemes[names[0]].page}
	for _, name := range names {
		theme := webThemes[name]
		files["/"+theme.page] = theme.page
		if name == "reader" || name == "gallery" {
			for _, file := range []string{"media-source.js", "media-favorites.js", "cinema.css", "cinema.js"} {
				files["/assets/"+file] = file
			}
		}
		for _, file := range theme.assets {
			files["/assets/"+file] = file
		}
	}
	data, _ := json.Marshal(names)
	return themeRoutes{files: files, script: append(append([]byte("window.__TAK_THEMES__ = "), data...), ';', '\n')}
}
