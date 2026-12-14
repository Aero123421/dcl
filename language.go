package main

import (
	"errors"
	"os"
	"strings"
)

var english bool

func tr(ja, en string) string {
	if english {
		return en
	}
	return ja
}

func selectLang(args []string) ([]string, error) {
	lang := os.Getenv("DCL_LANG")
	if lang == "" {
		for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
			if v := os.Getenv(k); v != "" {
				if strings.HasPrefix(v, "en") {
					lang = "en"
				}
				break
			}
		}
	}
	for i, s := range args {
		if s == "--" {
			break
		}
		if s == "--lang" || strings.HasPrefix(s, "--lang=") {
			n := 1
			lang = strings.TrimPrefix(s, "--lang=")
			if s == "--lang" {
				if i+1 == len(args) {
					return nil, errors.New("expected --lang ja or en")
				}
				n++
				lang = args[i+1]
			}
			args = append(args[:i:i], args[i+n:]...)
			break
		}
	}
	if lang != "" && lang != "ja" && lang != "en" {
		return nil, errors.New("expected --lang ja or en")
	}
	english = lang == "en"
	return args, nil
}
