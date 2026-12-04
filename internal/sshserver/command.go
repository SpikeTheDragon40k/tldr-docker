package sshserver

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/spikethedragon40k/tldr-docker/internal/pages"
)

// maxCommandLen bounds the exec payload. Anything longer is not a lookup.
const maxCommandLen = 256

// nameRe is the only shape a command name token may have.
var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._+-]{0,63}$`)

type action int

const (
	actionUsage action = iota
	actionPage
	actionSearch
	actionRandom
	actionVersion
	actionInteractive // no command: the TUI with a terminal, usage without
)

// request is a parsed SSH exec command.
type request struct {
	action   action
	name     string // page name, or search query
	platform string // "" for the server default
	lang     string // "" for the server default
	color    *bool  // nil: default
	theme    string // "light" or "dark" for the TUI, "" for the default
}

// parseCommand parses an exec payload such as "tar", "git commit -p linux"
// or "--search archive". Tokens are split on whitespace only: there is no
// shell, so quotes and other metacharacters are simply invalid in names.
func parseCommand(cmd string) (*request, error) {
	if len(cmd) > maxCommandLen {
		return nil, fmt.Errorf("command too long")
	}
	for _, r := range cmd {
		if r < 0x20 && r != '\t' || r == 0x7f {
			return nil, fmt.Errorf("invalid character in command")
		}
	}
	req := &request{}
	var words []string
	fields := strings.Fields(cmd)
	value := func(i *int, flag string) (string, error) {
		if *i+1 >= len(fields) {
			return "", fmt.Errorf("%s needs a value", flag)
		}
		*i++
		return fields[*i], nil
	}
	setAction := func(a action) error {
		if req.action != actionUsage && req.action != a {
			return fmt.Errorf("conflicting options")
		}
		req.action = a
		return nil
	}
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		flag, val, hasVal := strings.Cut(f, "=")
		if !strings.HasPrefix(f, "-") || f == "-" {
			words = append(words, f)
			continue
		}
		takesValue := flag == "-p" || flag == "--platform" || flag == "-L" || flag == "--language" || flag == "--theme"
		if hasVal && !takesValue {
			return nil, fmt.Errorf("option %s takes no value", flag)
		}
		var err error
		switch flag {
		case "-p", "--platform":
			if !hasVal {
				val, err = value(&i, flag)
			}
			val = strings.ToLower(val)
			if err == nil && !pages.ValidPlatform(val) {
				err = fmt.Errorf("invalid platform %q", val)
			}
			req.platform = val
		case "-L", "--language":
			if !hasVal {
				val, err = value(&i, flag)
			}
			if err == nil && !pages.ValidLang(val) {
				err = fmt.Errorf("invalid language %q", val)
			}
			req.lang = val
		case "-s", "--search":
			err = setAction(actionSearch)
		case "-r", "--random":
			err = setAction(actionRandom)
		case "-v", "--version":
			err = setAction(actionVersion)
		case "-h", "--help":
			return &request{action: actionUsage}, nil
		case "--color":
			t := true
			req.color = &t
		case "--theme":
			if !hasVal {
				val, err = value(&i, flag)
			}
			if err == nil && val != "light" && val != "dark" {
				err = fmt.Errorf("--theme must be light or dark")
			}
			req.theme = val
		case "--no-color":
			f := false
			req.color = &f
		case "--":
			words = append(words, fields[i+1:]...)
			i = len(fields)
		default:
			err = fmt.Errorf("unknown option %q", flag)
		}
		if err != nil {
			return nil, err
		}
	}

	switch req.action {
	case actionSearch:
		if len(words) == 0 {
			return nil, fmt.Errorf("--search needs a query")
		}
		q := pages.Sanitize(strings.Join(words, " "))
		if utf8.RuneCountInString(q) > pages.MaxQueryLen {
			return nil, fmt.Errorf("search query too long")
		}
		req.name = q
	case actionRandom, actionVersion:
		if len(words) > 0 {
			return nil, fmt.Errorf("unexpected argument %q", words[0])
		}
	case actionUsage:
		if len(words) == 0 {
			req.action = actionInteractive
			return req, nil
		}
		if len(words) == 1 && words[0] == "help" {
			return req, nil
		}
		for _, w := range words {
			if !nameRe.MatchString(strings.ToLower(w)) {
				return nil, fmt.Errorf("invalid command name %q", w)
			}
		}
		req.name = strings.ToLower(strings.Join(words, "-"))
		if !nameRe.MatchString(req.name) {
			return nil, fmt.Errorf("command name too long")
		}
		req.action = actionPage
	}
	return req, nil
}
