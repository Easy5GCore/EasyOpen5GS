package chronyconf

import (
	"fmt"
	"math"
	"net/netip"
	"path"
	"regexp"
	"strconv"
	"strings"
)

var (
	intRe      = regexp.MustCompile(`^[-+]?[0-9]{1,19}$`)
	floatRe    = regexp.MustCompile(`^[-+]?([0-9]+\.?[0-9]*|\.[0-9]+)([eE][-+]?[0-9]{1,3})?$`)
	hostLabel  = `[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?`
	hostnameRe = regexp.MustCompile(`^` + hostLabel + `(\.` + hostLabel + `)*\.?$`)
	ifaceRe    = regexp.MustCompile(`^[A-Za-z0-9_.:@-]{1,15}$`)
	refidRe    = regexp.MustCompile(`^[A-Za-z0-9._-]{1,4}$`)
	emailRe    = regexp.MustCompile(`^[A-Za-z0-9._%+-]{1,64}(@[A-Za-z0-9.-]{1,253})?$`)
	zoneRe     = regexp.MustCompile(`^[A-Za-z0-9_+-]{1,64}(/[A-Za-z0-9_+-]{1,64}){0,3}$`)
	pathRe     = regexp.MustCompile(`^/[A-Za-z0-9._/+@-]*$`)
	globRe     = regexp.MustCompile(`^/[A-Za-z0-9._/+@*?\[\]-]*$`)
	shortNetRe = regexp.MustCompile(`^[0-9]{1,3}(\.[0-9]{1,3}){0,2}$`)
)

// Validate checks every field of a parsed line: values of the right type
// and range, paths within the places the directive may use, options known
// and not given twice. It returns nil when the line may be written.
func Validate(l Line) []FieldError {
	d, ok := Lookup(l.Directive)
	if !ok {
		return []FieldError{{Message: fmt.Sprintf("%s is not a chrony directive", l.Directive)}}
	}
	var errs []FieldError
	add := func(field string, err error) {
		if err != nil {
			errs = append(errs, FieldError{Field: field, Message: err.Error()})
		}
	}
	if d.Name == "refclock" {
		if len(l.Args) != 2 {
			return []FieldError{{Message: "refclock needs a driver and its parameter"}}
		}
		drv, ok := d.Driver(l.Args[0])
		if !ok {
			add("args.0", fmt.Errorf("%q is not a refclock driver: one of PPS, SOCK, SHM, PHC, RTC", l.Args[0]))
		} else {
			add("args.1", checkValue(d, drv.Param, l.Args[1]))
			seen := map[string]bool{}
			for _, o := range l.DriverOptions {
				f := "driver_options." + o.Name
				var spec *OptionSpec
				for i := range drv.Options {
					if drv.Options[i].Name == o.Name {
						spec = &drv.Options[i]
					}
				}
				switch {
				case spec == nil:
					add(f, fmt.Errorf("%q is not an option of the %s driver", o.Name, drv.Name))
				case seen[o.Name]:
					add(f, fmt.Errorf("%s is given twice", o.Name))
				case spec.Value == nil && o.Value != "":
					add(f, fmt.Errorf("%s takes no value", o.Name))
				case spec.Value != nil:
					add(f, checkValue(d, *spec.Value, o.Value))
				}
				seen[o.Name] = true
			}
		}
	} else {
		if l.Form < 0 || l.Form >= len(d.Forms) {
			return []FieldError{{Message: fmt.Sprintf("%s has no argument form %d", d.Name, l.Form)}}
		}
		form := d.Forms[l.Form]
		if len(l.Args) > len(form) {
			add("", fmt.Errorf("%s takes %d arguments", d.Name, len(form)))
		}
		for i, a := range form {
			v := ""
			if i < len(l.Args) {
				v = strings.TrimSpace(l.Args[i])
			}
			f := fmt.Sprintf("args.%d", i)
			if v == "" {
				if !a.Optional {
					add(f, fmt.Errorf("%s is required", a.Name))
				}
				continue
			}
			if a.Repeat {
				for _, x := range strings.Fields(v) {
					add(f, checkValue(d, a, x))
				}
				continue
			}
			add(f, checkValue(d, a, v))
		}
		// allow/deny "all" needs nothing after it but may have a subnet.
	}
	seen := map[string]bool{}
	for _, o := range l.Options {
		f := "options." + o.Name
		spec, ok := d.Option(o.Name)
		switch {
		case !ok:
			add(f, fmt.Errorf("%q is not an option of %s", o.Name, d.Name))
		case seen[spec.Name] && !spec.Repeat:
			add(f, fmt.Errorf("%s is given twice", spec.Name))
		case spec.Value == nil && o.Value != "":
			add(f, fmt.Errorf("%s is a flag and takes no value", spec.Name))
		case spec.Value != nil && strings.TrimSpace(o.Value) == "":
			add(f, fmt.Errorf("%s needs a value (%s)", spec.Name, spec.Value.Name))
		case spec.Value != nil:
			add(f, checkValue(d, *spec.Value, o.Value))
		}
		if ok {
			seen[spec.Name] = true
		}
	}
	return errs
}

// checkValue checks one value (a single word) against its argument.
func checkValue(d *Directive, a Arg, v string) error {
	if v == "" {
		return fmt.Errorf("%s is empty", a.Name)
	}
	if strings.ContainsAny(v, " \t\r\n\x00") || strings.IndexFunc(v, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		return fmt.Errorf("%s must be a single word", a.Name)
	}
	if len(v) > 255 {
		return fmt.Errorf("%s is too long", a.Name)
	}
	switch a.Type {
	case TInt:
		if !intRe.MatchString(v) {
			return fmt.Errorf("%s must be a whole number", a.Name)
		}
		n, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return fmt.Errorf("%s must be a whole number", a.Name)
		}
		return inRange(a, n)
	case TFloat:
		if !floatRe.MatchString(v) {
			return fmt.Errorf("%s must be a number (for example 0.5 or 1e-3)", a.Name)
		}
		n, err := strconv.ParseFloat(v, 64)
		if err != nil || math.IsInf(n, 0) || math.IsNaN(n) {
			return fmt.Errorf("%s must be a number", a.Name)
		}
		return inRange(a, n)
	case TPort:
		if !intRe.MatchString(v) {
			return fmt.Errorf("%s must be a port number", a.Name)
		}
		n, _ := strconv.Atoi(v)
		if n < 0 || n > 65535 {
			return fmt.Errorf("%s must be a port, 0-65535", a.Name)
		}
	case THost:
		if _, err := netip.ParseAddr(v); err == nil {
			return nil
		}
		if strings.HasPrefix(v, "[") || !hostnameRe.MatchString(v) || len(v) > 253 {
			return fmt.Errorf("%q is not a hostname or IP address", v)
		}
	case TIP:
		ip, err := netip.ParseAddr(v)
		if err != nil || ip.Zone() != "" {
			return fmt.Errorf("%q is not an IP address", v)
		}
	case TSubnet:
		return checkSubnet(v)
	case TInterface:
		if v == "*" && d.Name == "hwtimestamp" {
			return nil
		}
		if !ifaceRe.MatchString(v) {
			return fmt.Errorf("%q is not a network interface name", v)
		}
	case TPath:
		return checkPath(a, v)
	case TEnum:
		for _, x := range a.Values {
			if v == x {
				return nil
			}
		}
		return fmt.Errorf("%s must be one of %s", a.Name, strings.Join(a.Values, ", "))
	case TRefid:
		if !refidRe.MatchString(v) {
			return fmt.Errorf("%s is 1-4 letters or digits", a.Name)
		}
	case TEmail:
		if !emailRe.MatchString(v) {
			return fmt.Errorf("%q is not a mail address", v)
		}
	case TTimezone:
		if !zoneRe.MatchString(v) || strings.Contains(v, "..") {
			return fmt.Errorf("%q is not a timezone name (such as right/UTC)", v)
		}
	case TKeyword:
		if v != a.Literal {
			return fmt.Errorf("%s expected", a.Literal)
		}
	case TCmdAddr:
		if strings.HasPrefix(v, "/") {
			if v == "/" {
				return fmt.Errorf("the command socket can't be turned off: %s", a.Note)
			}
			return checkPath(a, v)
		}
		ip, err := netip.ParseAddr(v)
		if err != nil || ip.Zone() != "" {
			return fmt.Errorf("%q is not an IP address or the socket's path", v)
		}
	default:
		return fmt.Errorf("%s: unknown type %s", a.Name, a.Type)
	}
	return nil
}

func inRange(a Arg, n float64) error {
	if a.Min != nil && n < *a.Min {
		return fmt.Errorf("%s must be at least %s", a.Name, fmtNum(*a.Min))
	}
	if a.Max != nil && n > *a.Max {
		return fmt.Errorf("%s must be at most %s", a.Name, fmtNum(*a.Max))
	}
	return nil
}

func fmtNum(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// checkSubnet accepts what allow/deny accept: an address, an address with
// a prefix length, or chrony's short IPv4 form ("192.168", "10/8").
func checkSubnet(v string) error {
	net, bits, hasBits := strings.Cut(v, "/")
	max := 32
	if ip, err := netip.ParseAddr(net); err == nil && ip.Zone() == "" {
		if ip.Is6() {
			max = 128
		}
	} else if !shortNetRe.MatchString(net) {
		return fmt.Errorf("%q is not an address or network", v)
	} else {
		for _, o := range strings.Split(net, ".") {
			if n, _ := strconv.Atoi(o); n > 255 {
				return fmt.Errorf("%q is not an address or network", v)
			}
		}
	}
	if hasBits {
		n, err := strconv.Atoi(bits)
		if err != nil || n < 0 || n > max || !intRe.MatchString(bits) {
			return fmt.Errorf("%q: the prefix length must be 0-%d", v, max)
		}
	}
	return nil
}

// checkPath confines a path: absolute, clean, plain characters, and within
// one of the argument's places.
func checkPath(a Arg, v string) error {
	re := pathRe
	if a.Glob {
		re = globRe
	}
	if !re.MatchString(v) || path.Clean(v) != v || strings.Contains(v, "/../") {
		return fmt.Errorf("%q is not a plain absolute path", v)
	}
	if a.Glob && strings.ContainsAny(path.Dir(v), "*?[]") {
		return fmt.Errorf("%q: only the file name may be a pattern", v)
	}
	if !PathAllowed(a.Paths, v) {
		return fmt.Errorf("%s must be %s", a.Name, Places(a.Paths))
	}
	return nil
}

// PathAllowed reports whether p is within places: an exact path, a shell
// pattern ("*" within one name), or "dir/**" for anything below dir.
func PathAllowed(places []string, p string) bool {
	for _, pl := range places {
		if dir, ok := strings.CutSuffix(pl, "/**"); ok {
			if strings.HasPrefix(p, dir+"/") && len(p) > len(dir)+1 {
				return true
			}
			continue
		}
		if ok, _ := path.Match(pl, p); ok || pl == p {
			return true
		}
	}
	return false
}

// Places says where a path may point, for a message.
func Places(places []string) string {
	var out []string
	for _, p := range places {
		if dir, ok := strings.CutSuffix(p, "/**"); ok {
			out = append(out, "under "+dir+"/")
		} else {
			out = append(out, p)
		}
	}
	switch len(out) {
	case 0:
		return "nowhere"
	case 1:
		return out[0]
	}
	return strings.Join(out[:len(out)-1], ", ") + " or " + out[len(out)-1]
}
