// quadit improve and quadit try: a number an agent makes better, try by
// try. A person or a chat's agent starts one; its agent proposes how it is
// measured and says what each try is; a person approves, limits and stops it.

package cli

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const improveUsage = `improve [KEY | project=KEY] | improve start PROJECT WHAT [agent=@WHO] [details=TEXT] [model=ID] [effort=LEVEL]
  | improve propose WHAT better=lower|higher script=FILE [unit=ms] [always=TEXT ...] [LIMITS] [why=TEXT] | improve approve KEY [LIMITS] | improve limits KEY LIMITS | improve stop KEY
  LIMITS are any of time=8h, tries=50, target=200 (target=none for none), or endless=yes`

const tryUsage = `try "WHAT YOU CHANGE AND WHY IT SHOULD HELP" [learned="WHAT THE LAST TRY SHOWED"]`

// limitFields are the fields that say when an improvement ends.
var limitFields = []string{"time", "tries", "target", "endless"}

// improve lists improvements, shows one, or changes one.
func (r *runner) improve(in input) error {
	usage := errors.New("usage: quadit " + improveUsage)
	if len(in.pos) == 0 {
		return readsWithFilters("/improvements")(r, in)
	}
	verb, words := in.pos[0], in.pos[1:]
	if len(words) == 0 && ownerArg(verb) == "task" {
		return readsWithFilters("/improvements/%s")(r, in)
	}
	a, err := argsFrom(in.f, append([]string{"script", "always"}, limitFields...)...)
	if err != nil {
		return err
	}
	limits, err := limitsFrom(in.f)
	if err != nil {
		return err
	}
	if len(limits) > 0 {
		a["limits"] = limits
	}
	switch {
	case verb == "start" && len(words) >= 2 && limits == nil:
		a["project"], a["what"] = words[0], strings.Join(words[1:], " ")
		return r.change("improve.start", a, in.approval)
	case verb == "propose" && len(words) >= 1 && len(in.f["script"]) > 0:
		a["what"] = strings.Join(words, " ")
		if a["script"], err = scriptFrom(in.f["script"][len(in.f["script"])-1]); err != nil {
			return err
		}
		if always := in.f["always"]; len(always) > 0 {
			a["always"] = always
		}
		return r.change("improve.propose", a, in.approval)
	case len(words) != 1:
		return usage
	}
	a["id"] = words[0]
	switch verb {
	case "approve":
		return r.change("improve.approve", a, in.approval)
	case "limits":
		return r.change("improve.limits", a, in.approval)
	case "stop":
		return r.change("improve.stop", a, in.approval)
	}
	return usage
}

// try says what the try under way is, and what the one before showed.
func (r *runner) try(in input) error {
	a, err := argsFrom(in.f)
	if err != nil {
		return err
	}
	a["idea"] = strings.Join(in.pos, " ")
	return r.change("improve.try", a, in.approval)
}

// scriptFrom reads the script that measures, from a file or, for -, from
// standard input.
func scriptFrom(path string) (string, error) {
	if path == "-" {
		return readStdin()
	}
	text, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("script=%s: %w", path, err)
	}
	return string(text), nil
}

// limitsFrom reads when an improvement ends, nil when the fields say
// nothing of it.
func limitsFrom(f map[string][]string) (map[string]any, error) {
	var out map[string]any
	for _, name := range limitFields {
		given := f[name]
		if len(given) == 0 {
			continue
		}
		if out == nil {
			out = map[string]any{}
		}
		v := given[len(given)-1]
		var err error
		switch name {
		case "time":
			var d time.Duration
			if d, err = time.ParseDuration(v); err != nil || d%time.Minute != 0 {
				return nil, fmt.Errorf("time=%s: write hours or minutes, such as 8h or 90m", v)
			}
			out["minutes"] = int(d / time.Minute)
		case "tries":
			if out["tries"], err = strconv.Atoi(v); err != nil {
				return nil, fmt.Errorf("tries=%s: give a number", v)
			}
		case "target":
			if v == "none" || v == "null" {
				out["target"] = nil
			} else if out["target"], err = strconv.ParseFloat(v, 64); err != nil {
				return nil, fmt.Errorf("target=%s: give a number, without its unit, or none", v)
			}
		case "endless":
			switch strings.ToLower(v) {
			case "yes", "true", "1", "on":
				out["endless"] = true
			case "no", "false", "0", "off":
				out["endless"] = false
			default:
				return nil, fmt.Errorf("endless=%s: yes or no", v)
			}
		}
	}
	return out, nil
}
