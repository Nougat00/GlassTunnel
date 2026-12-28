package main

import (
	"embed"
	"encoding/json"
	"strings"
)

// The app's translations, by English text, for the upload page. The TV app is
// given the same files by build.py.
//
//go:embed i18n/*.json
var i18n embed.FS

type voice struct {
	Lang string
	text map[string]string
}

// speak picks the first language the browser asks for that there is, English
// where there is none.
func speak(accept string) voice {
	for _, part := range strings.Split(strings.ToLower(accept), ",") {
		tag := strings.TrimSpace(strings.SplitN(part, ";", 2)[0])
		base := strings.SplitN(tag, "-", 2)[0]
		if base == "en" {
			break
		}
		for _, lang := range []string{tag, base} {
			data, e := i18n.ReadFile("i18n/" + lang + ".json")
			if e != nil {
				continue
			}
			v := voice{Lang: lang}
			if json.Unmarshal(data, &v.text) == nil {
				return v
			}
		}
	}
	return voice{Lang: "en"}
}
func (v voice) T(text string) string {
	if s := v.text[text]; s != "" {
		return s
	}
	return text
}
func (v voice) Dir() string {
	if v.Lang == "ar" {
		return "rtl"
	}
	return "ltr"
}
