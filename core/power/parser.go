package power

import (
	"regexp"
	"strings"
)

// Plan is one powercfg scheme line.
type Plan struct {
	GUID   string
	Name   string
	Active bool
}

var guidRe = regexp.MustCompile(`(?i)([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})`)

// ParseList parses `powercfg /list` output. Pure logic, no syscalls.
func ParseList(out string) []Plan {
	var plans []Plan
	for _, line := range strings.Split(out, "\n") {
		m := guidRe.FindString(line)
		if m == "" {
			continue
		}
		name := ""
		if i := strings.Index(line, "("); i >= 0 {
			if j := strings.Index(line[i:], ")"); j >= 0 {
				name = strings.TrimSpace(line[i+1 : i+j])
			}
		}
		active := strings.Contains(line, "*")
		plans = append(plans, Plan{GUID: strings.ToLower(m), Name: name, Active: active})
	}
	return plans
}

// Active returns the active plan GUID, or "".
func Active(plans []Plan) string {
	for _, p := range plans {
		if p.Active {
			return p.GUID
		}
	}
	return ""
}
