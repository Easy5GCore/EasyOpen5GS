package api

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/chronyconf"
)

// Every directive of the table comes with its manual text, and every
// option, driver and driver option a form shows has an explanation (the
// owner's rule: every option shows its catalog explanation).
func TestChronySpecExplainsEveryField(t *testing.T) {
	sp, err := chronySpec()
	if err != nil {
		t.Fatal(err)
	}
	if sp.Version == "" || len(sp.Directives) != len(chronyconf.Directives()) || len(sp.Groups) == 0 {
		t.Fatalf("spec: version %q, %d directives, %d groups", sp.Version, len(sp.Directives), len(sp.Groups))
	}
	for _, d := range sp.Directives {
		if d.Description == "" || d.Intro == "" {
			t.Errorf("%s: no manual text", d.Name)
		}
		doc := func(name string) bool {
			for _, o := range d.Docs {
				if strings.EqualFold(o.Name, name) && o.Description != "" {
					return true
				}
			}
			// Documented in the directive's own text (driftfile's interval).
			return strings.Contains(d.Description, name)
		}
		for _, o := range d.Options {
			if !doc(o.Name) {
				t.Errorf("%s: option %s has no explanation", d.Name, o.Name)
			}
		}
		for _, drv := range d.Drivers {
			if !doc(drv.Name) {
				t.Errorf("%s: driver %s has no explanation", d.Name, drv.Name)
			}
		}
	}
	// The spec is valid against its own schema (the client renders it).
	b, _ := json.Marshal(sp)
	var v any
	_ = json.Unmarshal(b, &v)
	reg := huma.NewMapRegistry("#/components/schemas/", huma.DefaultSchemaNamer)
	sch := reg.Schema(reflect.TypeFor[ChronySpec](), true, "ChronySpec")
	res := &huma.ValidateResult{}
	huma.Validate(reg, sch, huma.NewPathBuffer([]byte{}, 0), huma.ModeReadFromServer, v, res)
	if len(res.Errors) > 0 {
		t.Errorf("schema: %v", res.Errors[:min(5, len(res.Errors))])
	}
}

func TestSplitManual(t *testing.T) {
	intro, syn := splitManual("Does a thing.\n\nMore.\n\n• opt: what\n\nSyntax: thing [opt]")
	if intro != "Does a thing.\n\nMore." || syn != "thing [opt]" {
		t.Errorf("%q %q", intro, syn)
	}
}
