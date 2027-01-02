package chronyconf

import (
	"errors"
	"fmt"
	"strings"
)

// Opt is an option as written: its name and, unless it is a flag, its value.
type Opt struct {
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
}

// Line is a directive line in fields.
type Line struct {
	Directive string `json:"directive"`
	// Form is the argument list used (tempcomp: 0 or 1).
	Form int `json:"form,omitempty"`
	// Args follow the form's arguments: "" for an optional one left out, a
	// repeated one's values separated by single spaces. refclock: the
	// driver and its parameter (without the ":option"s).
	Args []string `json:"args"`
	// Options in the order written.
	Options []Opt `json:"options,omitempty"`
	// DriverOptions are a refclock parameter's options (":clear",
	// ":perm=0644").
	DriverOptions []Opt `json:"driver_options,omitempty"`
}

// MaxLine is the longest line chronyd reads (conf.c: MAX_LINE_LENGTH 2048,
// the newline included).
const MaxLine = 2047

// CommentChars start a comment line (chronyd: only as the first character
// that is not white space; there are no comments after a directive).
const CommentChars = "!;#%"

// ErrNotDirective: a comment or an empty line.
var ErrNotDirective = errors.New("not a directive")

// FieldError is a problem with one field of a line. Field is "args.N",
// "options.NAME", "driver_options.NAME" or "" for the line as a whole.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

func (e FieldError) Error() string {
	if e.Field == "" {
		return e.Message
	}
	return e.Field + ": " + e.Message
}

// Parse reads a directive line (as chronyd does: white space collapsed,
// the directive's name in any case). It checks the line's shape (known
// directive, its arguments, known options with their values present), not
// the values: Validate does that.
func Parse(text string) (Line, error) {
	t := strings.TrimSpace(text)
	if t == "" || strings.ContainsRune(CommentChars, rune(t[0])) {
		return Line{}, ErrNotDirective
	}
	if len(t) > MaxLine {
		return Line{}, fmt.Errorf("the line is longer than chronyd reads (%d characters)", MaxLine)
	}
	f := strings.Fields(t)
	name := lower(f[0])
	d, ok := Lookup(name)
	if !ok {
		if obsoleteWarned[name] {
			return Line{}, fmt.Errorf("%s is no longer supported by chronyd", name)
		}
		return Line{}, fmt.Errorf("%s is not a chrony directive", f[0])
	}
	toks := f[1:]
	if d.Name == "refclock" {
		return parseRefclock(d, toks)
	}
	var firstErr error
	for i, form := range d.Forms {
		args, rest, err := parseArgs(d, form, toks)
		if err == nil {
			var opts []Opt
			if opts, err = parseOptions(d, rest); err == nil {
				return Line{Directive: d.Name, Form: i, Args: args, Options: opts}, nil
			}
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return Line{}, firstErr
}

func isOption(d *Directive, tok string) bool {
	_, ok := d.Option(tok)
	return ok
}

func parseArgs(d *Directive, form []Arg, toks []string) ([]string, []string, error) {
	args := make([]string, len(form))
	i := 0
	for ai, a := range form {
		required := 0
		for _, b := range form[ai+1:] {
			if !b.Optional {
				required++
			}
		}
		switch {
		case a.Type == TKeyword:
			if i < len(toks) && lower(toks[i]) == a.Literal {
				args[ai] = a.Literal
				i++
			} else if !a.Optional {
				return nil, nil, FieldError{Field: fmt.Sprintf("args.%d", ai), Message: fmt.Sprintf("%s expected", a.Literal)}
			}
		case a.Repeat:
			var vals []string
			for i < len(toks)-required && !isOption(d, toks[i]) {
				vals = append(vals, toks[i])
				i++
			}
			if len(vals) == 0 && !a.Optional {
				return nil, nil, FieldError{Field: fmt.Sprintf("args.%d", ai), Message: fmt.Sprintf("%s: give at least one", a.Name)}
			}
			args[ai] = strings.Join(vals, " ")
		case a.Optional:
			if len(toks)-i > required && !isOption(d, toks[i]) {
				args[ai] = toks[i]
				i++
			}
		default:
			if i >= len(toks) {
				return nil, nil, FieldError{Field: fmt.Sprintf("args.%d", ai), Message: fmt.Sprintf("%s is missing", a.Name)}
			}
			args[ai] = toks[i]
			i++
		}
	}
	return args, toks[i:], nil
}

func parseOptions(d *Directive, toks []string) ([]Opt, error) {
	var out []Opt
	for i := 0; i < len(toks); i++ {
		o, ok := d.Option(toks[i])
		if !ok {
			if len(d.Options) == 0 {
				return nil, FieldError{Message: fmt.Sprintf("%s takes no more than its arguments: %q is one too many", d.Name, toks[i])}
			}
			return nil, FieldError{Message: fmt.Sprintf("%q is not an option of %s", toks[i], d.Name)}
		}
		if o.Value == nil {
			out = append(out, Opt{Name: o.Name})
			continue
		}
		if i+1 >= len(toks) {
			return nil, FieldError{Field: "options." + o.Name, Message: fmt.Sprintf("%s needs a value (%s)", o.Name, o.Value.Name)}
		}
		out = append(out, Opt{Name: o.Name, Value: toks[i+1]})
		i++
	}
	return out, nil
}

func parseRefclock(d *Directive, toks []string) (Line, error) {
	if len(toks) < 2 {
		return Line{}, FieldError{Message: "refclock needs a driver and its parameter"}
	}
	l := Line{Directive: d.Name, Args: []string{toks[0], ""}}
	parts := strings.Split(toks[1], ":")
	l.Args[1] = parts[0]
	for _, p := range parts[1:] {
		k, v, hasV := strings.Cut(p, "=")
		o := Opt{Name: k}
		if hasV {
			o.Value = v
		}
		l.DriverOptions = append(l.DriverOptions, o)
	}
	opts, err := parseOptions(d, toks[2:])
	if err != nil {
		return Line{}, err
	}
	l.Options = opts
	return l, nil
}

// Render writes the line as chronyd reads it: the directive, its arguments
// and its options, separated by single spaces.
func Render(l Line) (string, error) {
	d, ok := Lookup(l.Directive)
	if !ok {
		return "", fmt.Errorf("%s is not a chrony directive", l.Directive)
	}
	parts := []string{d.Name}
	if d.Name == "refclock" {
		if len(l.Args) != 2 {
			return "", errors.New("refclock needs a driver and its parameter")
		}
		p := l.Args[1]
		for _, o := range l.DriverOptions {
			p += ":" + o.Name
			if o.Value != "" {
				p += "=" + o.Value
			}
		}
		parts = append(parts, l.Args[0], p)
	} else {
		for _, a := range l.Args {
			if a = strings.Join(strings.Fields(a), " "); a != "" {
				parts = append(parts, a)
			}
		}
	}
	for _, o := range l.Options {
		parts = append(parts, o.Name)
		if o.Value != "" {
			parts = append(parts, o.Value)
		}
	}
	return strings.Join(parts, " "), nil
}

// Check parses and validates a line: nil when EasyOpen5GS may write it.
func Check(text string) error {
	l, err := Parse(text)
	if err != nil {
		return err
	}
	if errs := Validate(l); len(errs) > 0 {
		return errs[0]
	}
	return nil
}
