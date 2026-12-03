package session

import (
	"fmt"
	"strings"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
)

// A page is what the wizard shows at a time: one or more steps (parts),
// each a section of the page. The client sees only pages; the parts keep
// the logic of each setting in its own step_*.go file.
type page struct {
	id, name, title string
	parts           []part
}

// part is a step shown on a page.
type part struct {
	// name names the part in error messages, for example "DNS".
	name string
	// section is the heading shown above the part's fields; "" continues
	// the section before it.
	section string
	step    step
	// when says whether the part applies to the choices in cfg, which hold
	// the values of the parts before it; nil means always.
	when func(cfg *config.HarvesterConfig) bool
}

func (pt part) applies(cfg *config.HarvesterConfig) bool {
	return pt.when == nil || pt.when(cfg)
}

func (p *page) describe(cfg *config.HarvesterConfig, st *State) (*v1.WizardStep, error) {
	out := &v1.WizardStep{ID: p.id, Name: p.name, Title: p.title}
	var notes []string
	for _, pt := range p.parts {
		if !pt.applies(cfg) {
			continue
		}
		d, err := pt.step.describe(cfg, st)
		if err != nil {
			return nil, err
		}
		fields := d.Fields
		if pt.section != "" && len(fields) > 0 && len(out.Fields) > 0 {
			fields[0].Section = pt.section
		}
		out.Fields = append(out.Fields, fields...)
		out.Summary = append(out.Summary, d.Summary...)
		out.Warnings = append(out.Warnings, d.Warnings...)
		if d.Note != "" {
			notes = append(notes, d.Note)
		}
	}
	out.Note = strings.Join(notes, "\n\n")
	return out, nil
}

// preview sets the values in the draft, part by part, so a part that
// depends on an earlier one (for example DNS on the IPv4 method) sees it.
func (p *page) preview(draft *config.HarvesterConfig, values map[string]string) {
	for _, pt := range p.parts {
		if !pt.applies(draft) {
			continue
		}
		if pv, ok := pt.step.(previewer); ok {
			pv.preview(draft, values)
		}
	}
}

// submit checks every part that applies, on a draft that holds the values
// of the parts before it, and returns all their field errors. Without
// errors, it runs the parts' changes in order and commits them together.
//
// When a later part fails, the changes of the parts before it that act on
// the live system (for example the network) stay applied; submitting the
// page again applies them again.
func (p *page) submit(cfg *config.HarvesterConfig, st *State, values map[string]string) (*Submission, error) {
	draft, err := cfg.DeepCopy()
	if err != nil {
		return nil, err
	}
	draftState := *st
	errs := map[string]string{}
	type ready struct {
		name string
		sub  *Submission
	}
	var subs []ready
	async := false
	for _, pt := range p.parts {
		if !pt.applies(draft) {
			continue
		}
		sub, err := pt.step.submit(draft, &draftState, values)
		if err != nil {
			return nil, err
		}
		if len(sub.Errors) > 0 {
			for k, v := range sub.Errors {
				if _, ok := errs[k]; !ok {
					errs[k] = v
				}
			}
		} else {
			subs = append(subs, ready{name: pt.name, sub: sub})
			async = async || sub.Async
		}
		if pv, ok := pt.step.(previewer); ok {
			pv.preview(draft, values)
		}
	}
	if len(errs) > 0 {
		return &Submission{Errors: errs}, nil
	}
	return &Submission{Async: async, Run: func() (Commit, error) {
		var commits []Commit
		for _, r := range subs {
			c, err := r.sub.Run()
			if err != nil {
				if len(subs) > 1 && r.name != "" {
					return nil, fmt.Errorf("%s: %w", r.name, err)
				}
				return nil, err
			}
			commits = append(commits, c)
		}
		return func(cfg *config.HarvesterConfig, st *State) {
			for _, c := range commits {
				c(cfg, st)
			}
		}, nil
	}}, nil
}
